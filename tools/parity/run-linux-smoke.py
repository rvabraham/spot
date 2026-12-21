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
preview_replay = runpy.run_path(str(Path(__file__).with_name("preview-wire.py")))
probe_preview = preview_replay["probe_preview"]
changed_descriptors = preview_replay["CHANGED_DESCRIPTORS"]


def probe(prefix, client, server, root, server_flags=(), preview=False, replay=False):
    sock = root / "s"
    endpoint = f"unix://{sock}"
    env = {**os.environ, "HOME": str(root), "XDG_RUNTIME_DIR": str(root), "XDG_CONFIG_HOME": str(root),
           "XDG_STATE_HOME": str(root), "TERM": "xterm", "LC_ALL": "C.UTF-8"}

    def cli(*args):
        return subprocess.check_output([*prefix, client, "-S", endpoint, "--autostart=false", *args],
                                       env=env, stderr=subprocess.PIPE, text=True, timeout=15)

    shell, wire, preview_wire = {}, {}, {}
    with (root / "server.log").open("wb") as log:
        process = subprocess.Popen([*prefix, server, "server", "run", "--listen", endpoint, "--restore=false", *server_flags],
                                   cwd=root, env=env, stdout=log, stderr=log)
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
            if preview:
                fixture = SimpleNamespace(sock=sock, calls=[])
                selector = {"session_id": created["session_id"], "block_id": block}
                method = "com.superlogical.terminal.input"
                for revision in (31, 57):
                    with Control().connect(fixture, api_revision=revision) as peer:
                        preview_wire[f"device-policy-feature-{revision}"] = peer.welcome.get("features", [])
                        peer.call("session.attach", session_id=created["session_id"])
                        result = peer.call(method, **selector, args={"parts": [{"paste": "preview-input"}, {"key": "enter"}]})
                        if revision == 31:
                            preview_wire["terminal.input-revision"] = json.loads(fixture.calls[-1]["stderr"])["error"] if result is None else result
                        else:
                            preview_wire["terminal.input"] = result
                            peer.call(method, **selector, args={"parts": [{"text": "should-not-write"}, {"text": "x", "paste": "y"}]})
                            preview_wire["terminal.input-invalid"] = json.loads(fixture.calls[-1]["stderr"])["error"]
                screen = cli("capture", "-s", "smoke", "-b", block, "--trim")
                preview_wire["terminal.input-effect"] = "reply:preview-input" in screen and "should-not-write" not in screen
                if replay:
                    preview_wire.update(probe_preview(Control, fixture, created, root,
                                                      lambda: cli("capture", "-s", "smoke", "-b", block, "--trim")))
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
            return shell, wire, preview_wire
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
    parser.add_argument("--preview-replay", action="store_true", help="also replay the changed Preview descriptors")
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
        preview = label == "Preview"
        baseline_shell, baseline_wire, baseline_preview = probe(prefix, client.resolve(), client.resolve(), r,
                                                                 preview=preview, replay=args.preview_replay)
        flags = () if preview else ("--api-revision=31",)
        if preview and args.preview_replay:
            flags += ("--fixture-filesystem",)
        spot_shell, spot_wire, spot_preview = probe(prefix, client.resolve(), args.spot.resolve(), s, flags,
                                                    preview=preview, replay=args.preview_replay)
        shell = [k for k, ok in baseline_shell.items() if ok]
        shell_diff = [k for k in shell if not spot_shell[k]]
        wire_diff = [k for k, expected in baseline_wire.items() if expected != spot_wire[k]]
        print(f"{label}: shell {len(shell) - len(shell_diff)}/{len(shell)}; "
              f"wire {len(baseline_wire) - len(wire_diff)}/{len(baseline_wire)}", flush=True)
        for k in wire_diff:
            print(f"  {k}: Rex={baseline_wire[k]!r}, Spot={spot_wire[k]!r}", flush=True)
        for k in shell_diff:
            print(f"  {k}: failed on Spot", flush=True)
        preview_diff = [k for k, expected in baseline_preview.items() if expected != spot_preview[k]]
        if preview:
            print(f"Preview extended wire: {len(baseline_preview) - len(preview_diff)}/{len(baseline_preview)}", flush=True)
            if args.preview_replay:
                matched = sum(baseline_preview[k] == spot_preview[k] for k in changed_descriptors)
                print(f"Preview changed descriptor replays: {matched}/{len(changed_descriptors)}", flush=True)
            for k in preview_diff:
                print(f"  {k}: replies differ (see results.json)", flush=True)
        results[label] = dict(shell=dict(rex=baseline_shell, spot=spot_shell),
                              wire=dict(rex=baseline_wire, spot=spot_wire),
                              preview_wire=dict(rex=baseline_preview, spot=spot_preview))
        passed &= not (shell_diff or wire_diff or preview_diff) and (not preview or baseline_preview["terminal.input-effect"])
    (work / "results.json").write_text(json.dumps(results, indent=2) + "\n")
    return 0 if passed else 1


if __name__ == "__main__":
    raise SystemExit(main())
