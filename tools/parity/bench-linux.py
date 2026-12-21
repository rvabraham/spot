#!/usr/bin/env python3
"""Benchmark private Linux backends with the same real Rex CLI."""

import argparse
import json
import math
import os
import select
import statistics
import subprocess
import tempfile
import time
from pathlib import Path


def receive(fd, expected):
    ready, _, _ = select.select([fd], [], [], 60)
    if not ready or os.read(fd, 4096) != expected:
        raise RuntimeError(f"terminal did not acknowledge {expected!r}")


def pss(pid):
    for line in Path(f"/proc/{pid}/smaps_rollup").read_text().splitlines():
        if line.startswith("Pss:"):
            return int(line.split()[1])
    raise RuntimeError("server PSS is unavailable")


def percentile(samples, fraction):
    ordered = sorted(samples)
    return ordered[math.ceil(len(ordered) * fraction) - 1]


def benchmark(client, backend, root, data, panes):
    endpoint = f"unix://{root / 's'}"
    env = {"HOME": str(root), "XDG_RUNTIME_DIR": str(root), "XDG_STATE_HOME": str(root),
           "XDG_CONFIG_HOME": str(root), "PATH": os.defpath, "TERM": "xterm", "LC_ALL": "C.UTF-8"}

    def cli(*args):
        command = [client, "-S", endpoint, "--autostart=false", *args]
        result = subprocess.run(command, env=env, capture_output=True, text=True, timeout=60)
        if result.returncode != 0:
            raise RuntimeError(f"{command}: {result.stderr.strip()}")
        return result.stdout

    with (root / "server.log").open("wb") as log:
        child = subprocess.Popen([backend, "server", "run", "--listen", endpoint, "--restore=false"],
                                 env=env, stderr=log, stdout=log)
        try:
            deadline = time.monotonic() + 10
            while not (root / "s").is_socket():
                if child.poll() is not None or time.monotonic() > deadline:
                    raise RuntimeError(f"backend did not start; see {root / 'server.log'}")
                time.sleep(.01)
            cli("ls")
            before = pss(child.pid)
            started = time.monotonic()
            cli("new", "panes", "--", "sleep", "300")
            for _ in range(panes - 1):
                cli("split", "-s", "panes", "--", "sleep", "300")
            elapsed = time.monotonic() - started
            blocks = json.loads(cli("block", "ls", "-s", "panes", "--json"))["blocks"]
            if len(blocks) != panes:
                raise RuntimeError(f"expected {panes} panes, found {len(blocks)}")
            pane_pss = (pss(child.pid) - before) / panes
            cli("kill", "panes")

            fifo = root / "ack"
            os.mkfifo(fifo)
            with os.fdopen(os.open(fifo, os.O_RDWR | os.O_NONBLOCK), "rb", buffering=0) as ack:
                cli("new", "latency", "--", "sh", "-c",
                    'printf "ready\\n" >"$1"; while IFS= read -r msg; do printf "%s\\n" "$msg" >"$1"; done',
                    "sh", str(fifo))
                receive(ack.fileno(), b"ready\n")
                latencies = []
                for i in range(40):
                    msg = f"sample{i}\n"
                    started = time.monotonic()
                    cli("send", "-s", "latency", msg)
                    receive(ack.fileno(), msg.encode())
                    latencies.append((time.monotonic() - started) * 1e3)
                cli("kill", "latency")

                cli("new", "throughput", "--", "sh", "-c",
                    'printf "ready\\n" >"$1"; IFS= read -r _; cat "$2" || exit; printf "done\\n" >"$1"; sleep 30',
                    "sh", str(fifo), str(data))
                receive(ack.fileno(), b"ready\n")
                started = time.monotonic()
                cli("send", "-s", "throughput", "go\n")
                receive(ack.fileno(), b"done\n")
                throughput = data.stat().st_size / (1024 ** 2) / (time.monotonic() - started)
            return {"panes": len(blocks), "setup_s": elapsed, "pss_kib_per_pane": pane_pss,
                    "input_ms_median": statistics.median(latencies), "input_ms_p95": percentile(latencies, .95),
                    "pty_mib_per_s": throughput}
        finally:
            if child.poll() is None:
                child.terminate()
                try:
                    child.wait(15)
                except subprocess.TimeoutExpired:
                    child.kill()
                    child.wait()


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("client", type=Path)
    parser.add_argument("backends", type=Path, nargs="+")
    parser.add_argument("--trace-dir", type=Path, required=True)
    parser.add_argument("--panes", type=int, default=51)
    parser.add_argument("--mib", type=int, default=32)
    parser.add_argument("--repetitions", type=int, default=3)
    args = parser.parse_args()
    work = Path(tempfile.mkdtemp(prefix="bm-", dir=args.trace_dir.resolve()))
    data = work / "cat.txt"
    line = b"x" * 63 + b"\n"
    with data.open("wb") as output:
        for _ in range(args.mib):
            output.write(line * (1024 ** 2 // len(line)))
    print(f"Evidence: {work}", flush=True)
    rows = {}
    for trial in range(args.repetitions):
        for i, binary in enumerate(args.backends):
            root = work / f"{trial}-{i}"
            root.mkdir(mode=0o700)
            result = benchmark(args.client.resolve(), binary.resolve(), root, data, args.panes)
            rows.setdefault(str(binary), []).append(result)
            print(json.dumps(dict(backend=str(binary), trial=trial + 1, **result)), flush=True)
    summary = {binary: {k: statistics.median(row[k] for row in records) for k in records[0]}
               for binary, records in rows.items()}
    (work / "results.json").write_text(json.dumps(dict(trials=rows, medians=summary), indent=2) + "\n")
    print(json.dumps(summary, indent=2))


if __name__ == "__main__":
    main()
