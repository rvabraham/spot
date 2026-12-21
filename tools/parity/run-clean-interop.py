"""Replay passing shell-queue CLI checks against a private clean server."""
import argparse
import contextlib
import csv
import json
import os
from pathlib import Path
import re
import runpy
import subprocess
import tempfile
import time
from collections import Counter

HERE = Path(__file__).resolve().parent
ROOT = Path(os.environ.get("SPOT_REX_MAP", HERE.parents[2] / "rex-map"))
QUEUE = runpy.run_path(str(HERE / "run-shell-queue.py"))
COMMANDS = {
    "new", "ls", "run", "split", "session new", "session ls", "session inspect",
    "window new", "window ls", "window inspect", "block new", "block ls",
    "block inspect", "send", "block send", "send-key", "block send-key",
    "capture", "block capture", "events", "do", "config check",
}
INDEPENDENT = {"config check", "ls", "new", "session new", "session ls", "events"}


def command(row):
    return re.match(r"rex(?: [a-z][a-z0-9-]*)+", row["item"])[0][4:]


def cases():
    rows = {}
    for ledger in ("shell-queue-results.json", "preview-queue-results.json"):
        results = json.loads((ROOT / "research" / ledger).read_text())["results"]
        for key, row in results.items():
            if row["section"] != "CLI" or row["status"] != "pass":
                continue
            if command(row) in COMMANDS:
                rows[key] = row
    return sorted(rows.items(), key=lambda item: (item[1]["item"], item[1]["variant"] or ""))


@contextlib.contextmanager
def server(fixture, binary, *options):
    with fixture.trace.open("w") as log:
        proc = subprocess.Popen(
            [binary, "server", "run", "--listen", fixture.endpoint,
             "--state-dir", fixture.path / "state", "--restore=false", *options],
            cwd=fixture.path, env=fixture.env, stdout=log, stderr=log,
        )
        try:
            for _ in range(100):
                if proc.poll() is not None:
                    break
                if fixture.sock.is_socket():
                    yield
                    return
                time.sleep(.05)
            raise RuntimeError(f"Private clean server did not start: {fixture.trace}")
        finally:
            if proc.poll() is None:
                proc.terminate()
                try:
                    proc.wait(timeout=5)
                except subprocess.TimeoutExpired:
                    proc.kill()
                    proc.wait()


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    for name in ("clean", "stable", "preview", "output"):
        parser.add_argument(name, type=lambda p: Path(p).resolve())
    parser.add_argument("--baseline", type=Path, help="Include matching pre-fix results")
    parser.add_argument("--trace-dir", type=Path, default=Path.home() / "rex-trace",
                        help="Private socket and evidence parent directory")
    args = parser.parse_args()
    rows = cases()
    trace = Path(tempfile.mkdtemp(prefix="clean-interop-", dir=args.trace_dir))
    baseline = {}
    if args.baseline:
        with args.baseline.open(newline="") as handle:
            for row in csv.DictReader(handle, delimiter="\t"):
                baseline[row["queue_id"], row["cli"]] = (row["result"], row["detail"])
    counts = Counter()
    with args.output.open("w", newline="") as out:
        writer = csv.writer(out, delimiter="\t", lineterminator="\n")
        writer.writerow(("queue_id", "command", "variant", "cli", "result", "detail") +
                        (("before_result", "before_detail") if args.baseline else ()))
        for label, binary in (("Stable", args.stable), ("Preview", args.preview)):
            for key, row in rows:
                path = Path(tempfile.mkdtemp(prefix="ci-", dir=trace))
                fixture = QUEUE["Fixture"](args.clean, path, path / "server.log")
                with server(fixture, args.clean):
                    setup_error = None
                    try:
                        fixture.setup()
                    except AssertionError:
                        setup_error = fixture.calls[-1]["stderr"].strip()
                        fixture.sid = fixture.win = fixture.block = ""
                    fixture.binary = binary
                    fixture.calls.clear()
                    if setup_error and command(row) not in INDEPENDENT:
                        status, detail = "fail", f"Private terminal setup failed: {setup_error}"
                    else:
                        try:
                            status, detail = QUEUE["cli"](fixture, row["item"], row["variant"] or "")
                        except Exception as err:
                            status, detail = "fail", f"{type(err).__name__}: {err}"
                (path / "calls.json").write_text(json.dumps(fixture.calls, indent=2) + "\n")
                if status != "pass":
                    error = next((call["stderr"].strip() for call in fixture.calls
                                  if call["exit"] not in (0, -15) and call["stderr"].strip()), "")
                    if error:
                        detail += " " + error.splitlines()[0]
                result = "pass" if status == "pass" else "fail"
                counts[label, result] += 1
                writer.writerow((key, row["item"], row["variant"] or "—", label, result, detail) +
                                (baseline[key, label] if args.baseline else ()))
                out.flush()
    for (label, result), count in sorted(counts.items()):
        print(f"{label} {result}: {count}")
    print(f"Evidence: {trace}")


if __name__ == "__main__":
    main()
