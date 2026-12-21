#!/usr/bin/env python3
"""Compare a focused set of Linux CLI and control probes without rex-map."""

import argparse
import json
import os
import runpy
import subprocess
import tempfile
import time
from pathlib import Path
from types import SimpleNamespace


Control = runpy.run_path(str(Path(__file__).with_name("fixture-control.py")))["Control"]


def probe(prefix, client, server, root, server_flags=()):
    sock = root / "s"
    endpoint = f"unix://{sock}"
    env = {**os.environ, "HOME": str(root), "XDG_RUNTIME_DIR": str(root), "XDG_CONFIG_HOME": str(root),
           "XDG_STATE_HOME": str(root), "TERM": "xterm", "LC_ALL": "C.UTF-8"}

    def cli(*args):
        return subprocess.check_output([*prefix, client, "-S", endpoint, "--autostart=false", *args],
                                       env=env, stderr=subprocess.PIPE, text=True, timeout=15)

    shell, wire = {}, {}
    with (root / "server.log").open("wb") as log:
        process = subprocess.Popen([*prefix, server, "server", "run", "--listen", endpoint, "--restore=false", *server_flags],
                                   env=env, stdout=log, stderr=log)
        try:
            end = time.monotonic() + 12
            while not sock.is_socket():
                if process.poll() is not None or time.monotonic() > end:
                    raise RuntimeError(f"server did not start; see {root / 'server.log'}")
                time.sleep(.02)
            shell["empty-status"] = json.loads(cli("server", "status", "--json"))["session_count"] == 0
            created = json.loads(cli("new", "smoke", "--json", "--", "sh", "-c",
                                     'while IFS= read -r line; do printf "reply:%s\\n" "$line"; done'))
            shell["new"] = created["session_id"].startswith("session:") and len(created["initial_windows"]) == 1
            shell["ls"] = any(line.split()[:1] == ["smoke"] for line in cli("ls").splitlines())
            block, = created["initial_windows"][0]["block_ids"]
            split = json.loads(cli("split", "--session", "smoke", "--json", "--", "sleep", "60"))
            shell["split"] = split["anchor_id"] == block and len(split["block_ids"]) == 1
            listed = json.loads(cli("block", "ls", "-s", "smoke", "--json"))
            shell["block-list"] = {item["block_id"] for item in listed["blocks"]} == {block, *split["block_ids"]}
            shell["send"] = cli("send", "-s", "smoke", "-b", block, "parity\n") == ""
            shell["capture"] = False
            for _ in range(30):
                if "reply:parity" in cli("capture", "-s", "smoke", "-b", block, "--trim"):
                    shell["capture"] = True
                    break
                time.sleep(.03)
            cli("kill", "smoke")
            shell["kill"] = json.loads(cli("server", "status", "--json"))["session_count"] == 0
            shell["ls-after-kill"] = not any(line.split()[:1] == ["smoke"] for line in cli("ls").splitlines())

            fixture = SimpleNamespace(sock=sock, calls=[])
            with Control().connect(fixture, api_revision=31) as peer:
                wire["welcome-base"] = {k: peer.welcome[k] for k in ("protocol", "api_revision", "limits")}
                status = peer.call("server.status")
                listener, = status["listeners"]
                wire["server.status"] = {k: status[k] for k in ("exit_empty", "session_count")}
                wire["server.status"]["listener"] = {k: listener[k] for k in ("transport", "admission", "primary")}
                wire["server.status"]["socket_matches"] = listener["endpoint"] == endpoint and listener["addresses"] == [str(sock)]
                wire["server.whoami"] = peer.call("server.whoami")
                wire["session.list"] = peer.call("session.list")
                peer.call("parity.missing")
                wire["unknown-method"] = json.loads(fixture.calls[-1]["stderr"])["error"]
                version = peer.call("server.version")
                wire["server.version"] = {k: version[k] for k in ("api_revision", "platform", "dirty")}
            client_revision = json.loads(cli("version", "--json"))["api_revision"]
            with Control().connect(fixture, api_revision=client_revision) as peer:
                wire["welcome-client-revision"] = {k: peer.welcome[k] for k in ("api_revision", "api_server_revision")}
            return shell, wire
        finally:
            if process.poll() is None:
                process.terminate()
                try:
                    process.wait(10)
                except subprocess.TimeoutExpired:
                    process.kill()
                    process.wait()


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("spot", type=Path)
    parser.add_argument("stable", type=Path)
    parser.add_argument("preview", type=Path)
    parser.add_argument("--trace-dir", type=Path, required=True)
    parser.add_argument("--emulator", type=Path)
    args = parser.parse_args()
    work = Path(tempfile.mkdtemp(prefix="linux-", dir=args.trace_dir.resolve()))
    print(f"Evidence: {work}", flush=True)
    prefix = [args.emulator.resolve()] if args.emulator else []
    results = {}
    passed = True
    for label, client in (("Stable", args.stable), ("Preview", args.preview)):
        r, s = work / (label[0] + "r"), work / (label[0] + "s")
        r.mkdir(mode=0o700)
        s.mkdir(mode=0o700)
        baseline_shell, baseline_wire = probe(prefix, client.resolve(), client.resolve(), r)
        flags = ("--api-revision=57",) if label == "Preview" else ()
        spot_shell, spot_wire = probe(prefix, client.resolve(), args.spot.resolve(), s, flags)
        shell = [k for k, ok in baseline_shell.items() if ok]
        shell_diff = [k for k in shell if not spot_shell[k]]
        wire_diff = [k for k, expected in baseline_wire.items() if expected != spot_wire[k]]
        print(f"{label}: shell {len(shell) - len(shell_diff)}/{len(shell)}; "
              f"wire {len(baseline_wire) - len(wire_diff)}/{len(baseline_wire)}", flush=True)
        for k in wire_diff:
            print(f"  {k}: Rex={baseline_wire[k]!r}, Spot={spot_wire[k]!r}", flush=True)
        for k in shell_diff:
            print(f"  {k}: failed on Spot", flush=True)
        results[label] = dict(shell=dict(rex=baseline_shell, spot=spot_shell),
                              wire=dict(rex=baseline_wire, spot=spot_wire))
        passed &= not (shell_diff or wire_diff)
    (work / "results.json").write_text(json.dumps(results, indent=2) + "\n")
    return 0 if passed else 1


if __name__ == "__main__":
    raise SystemExit(main())
