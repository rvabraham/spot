"""Run every headless shell-queue row in isolated real/clean fixtures."""
import argparse
from collections import Counter
from concurrent.futures import ThreadPoolExecutor
import contextlib
import csv
import json
import os
from pathlib import Path
import re
import runpy
import signal
import subprocess
import tempfile
import threading
import time

HERE = Path(__file__).resolve().parent
QUEUE = runpy.run_path(str(HERE / "run-shell-queue.py"))
BASE = QUEUE["Fixture"]


class Fixture(BASE):
    def __init__(self, binary, path, trace):
        super().__init__(binary, path, trace)
        (path / "state").chmod(0o700)
        self.backend = BACKENDS.get(binary, binary)
        self.server_brand = SERVER_BRAND if self.backend != self.binary else "Rex"
        self.env.update(REX_RUNTIME_DIR=str(path / "tmp"), REX_CONFIG=str(self.config))
        self.env.update(SPOT_RUNTIME_DIR=str(path / "tmp"), SPOT_CONFIG=str(self.config))
        self.detached = []
        CASE.fixtures.append(self)

    def call(self, *args):
        result = super().call(*args)
        if args[:2] == ("server", "start") and result["exit"] == 0:
            status = self.parse(result)
            if isinstance(status, dict) and type(status.get("pid")) is int:
                self.detached.append((status["pid"], self.endpoint))
        return result

    def stop_detached(self):
        for pid, endpoint in self.detached:
            command = subprocess.run(["/bin/ps", "-p", str(pid), "-o", "command="],
                                     capture_output=True, text=True).stdout.strip()
            if not any(command.startswith(f"{binary} server run --listen {endpoint} ")
                       for binary in (self.backend, "rex", "spot")):
                continue
            try:
                os.kill(pid, signal.SIGTERM)
            except ProcessLookupError:
                pass

    def argv(self, *args):
        argv = super().argv(*args)
        # These local commands manage backend-owned runtime and log files.
        if args[:2] in {("server", "start"), ("server", "stop"), ("server", "logs")}:
            argv[0] = str(self.backend)
        return argv

    @contextlib.contextmanager
    def server(self, *options, setup=True):
        flags = ["--listen", self.endpoint, "--state-dir", self.path / "state", "--restore=false"]
        if self.backend == self.binary:
            flags += ["--config", self.config]
        else:
            flags += ["--fixture-filesystem"]
        with self.trace.open("w") as log:
            argv = [self.backend, "server", "run", *flags, *options]
            proc = subprocess.Popen(argv, cwd=self.path, env=self.env, stdout=log, stderr=log)
            try:
                deadline = time.monotonic() + self.request_timeout
                while time.monotonic() < deadline:
                    if proc.poll() is not None:
                        raise RuntimeError(f"server run exited {proc.returncode}: {self.trace.read_text().strip()}")
                    if self.sock.is_socket():
                        break
                    time.sleep(.025)
                else:
                    raise RuntimeError("private socket did not appear")
                if setup:
                    self.setup()
                yield proc
            finally:
                if proc.poll() is None:
                    proc.terminate()
                    try:
                        proc.wait(timeout=self.process_timeout)
                    except subprocess.TimeoutExpired:
                        proc.kill()
                        proc.wait()


def run_case(trace, label, binary, group, line):
    item, variant = re.match(r"^- \*\*`([^`]+)`(?: · `([^`]+)`)?", line).groups()
    key = QUEUE["row_id"](group, line)
    path = trace / label / key
    path.mkdir(mode=0o700)
    CASE.fixtures = []
    f = Fixture(binary, path, path / "server.log")
    try:
        with f.server():
            f.calls.clear()
            probe = {"CLI": "cli", "Events": "event", "Lua coverage candidates": "lua"}.get(group, "api")
            status, detail = QUEUE[probe](f, item, variant or "") if probe == "cli" else QUEUE[probe](f, item)
    except Exception as error:
        status, detail = "fail", f"{type(error).__name__}: {error}"
    finally:
        for fixture in CASE.fixtures:
            fixture.stop_detached()
    if status == "pass" and not f.calls:
        status, detail = "fail", "No recorded assertion calls: " + detail
    row = dict(queue_id=key, command=item, variant=variant or "—", section=group, result=status, detail=detail)
    row["calls"] = f.calls
    return row


def run_suite(label, binary, trace, jobs, rows):
    (trace / label).mkdir()
    with ThreadPoolExecutor(max_workers=jobs) as pool:
        output = list(pool.map(lambda row: run_case(trace, label, binary, *row), rows))
    print(label, dict(Counter(row["result"] for row in output)), flush=True)
    (trace / f"{label}.json").write_text(json.dumps(output, indent=2) + "\n")
    return output


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    for name in ("clean", "stable", "preview", "output"):
        parser.add_argument(name, type=lambda p: Path(p).resolve())
    parser.add_argument("--jobs", type=int, default=4)
    parser.add_argument("--server-brand", default="Spot", help="Product name in backend server logs")
    parser.add_argument("--real-baseline", type=Path, help="Reuse Stable-real.json and Preview-real.json from this directory")
    parser.add_argument("--wire-ledger", type=Path)
    parser.add_argument("--before", type=Path, help="Previous full clean TSV, for before counts")
    args = parser.parse_args()
    global SERVER_BRAND
    SERVER_BRAND = args.server_brand
    if any(not binary.is_file() or not binary.is_relative_to(Path.home() / "rex-trace")
           for binary in (args.stable, args.preview)):
        parser.error("Stable and Preview must be copied executables under ~/rex-trace")
    trace = Path(tempfile.mkdtemp(prefix="sq-", dir=Path.home() / "rex-trace"))
    print(f"Evidence: {trace}", flush=True)
    rows = list(QUEUE["rows"]())
    # Nested lifecycle fixtures constructed by the original probes must also
    # start the selected server, not the copied client binary.
    QUEUE["cli"].__globals__["Fixture"] = Fixture
    baseline = {}
    before = {}
    if args.before:
        with args.before.open() as previous:
            before = {(r["queue_id"], r["cli"]): r["result"] for r in csv.DictReader(previous, delimiter="\t")}
    results = []
    for name, client in (("Stable", args.stable), ("Preview", args.preview)):
        label = f"{name}-real"
        if args.real_baseline:
            real = json.loads((args.real_baseline / f"{label}.json").read_text())
        else:
            real = run_suite(label, client, trace, args.jobs, rows)
        assert len(real) == len(rows)
        baseline.update({(name, row["queue_id"]): row for row in real})
        BACKENDS[client] = args.clean
        clean = run_suite(f"{name}-clean", client, trace, args.jobs, rows)
        del BACKENDS[client]
        hits = sum(r["result"] == "pass" and baseline[name, r["queue_id"]]["result"] == "pass" for r in clean)
        denom = sum(r["result"] == "pass" for r in real)
        print(f"{name} matches on real passes: {hits}/{denom} ({hits / denom:.1%})", flush=True)
        results.extend((name, r) for r in clean)
    fields = ("queue_id", "command", "variant", "cli", "result", "detail", "before_result", "before_detail", "section", "real_result")
    wire = []
    if args.wire_ledger:
        with args.wire_ledger.open(newline="") as source:
            wire = [row for row in csv.DictReader(source, delimiter="\t") if row["cli"] == "Wire"]
    with args.output.open("w", newline="") as output:
        writer = csv.DictWriter(output, fields, delimiter="\t", lineterminator="\n")
        writer.writeheader()
        for name, r in results:
            r = dict(r, cli=name, real_result=baseline[name, r["queue_id"]]["result"],
                     before_result=before.get((r["queue_id"], name), ""))
            error = next((c["stderr"].splitlines()[0] for c in r.pop("calls") if c.get("stderr") and c["exit"] not in (0, -15)), "")
            if r["result"] == "fail" and error:
                r["detail"] += f" {error}"
            writer.writerow(r)
        writer.writerows(wire)


BACKENDS = {}
SERVER_BRAND = "Spot"
CASE = threading.local()

if __name__ == "__main__":
    main()
