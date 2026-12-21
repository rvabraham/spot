#!/usr/bin/env python3
"""Inventory the Rex Linux help trees and compare isolated CLI workflows."""

import argparse
import contextlib
import json
import os
import re
import subprocess
import tempfile
import time
from collections import deque
from pathlib import Path


def env_for(root):
    return {**os.environ, **dict.fromkeys(("HOME", "XDG_CONFIG_HOME", "XDG_RUNTIME_DIR", "XDG_STATE_HOME"), str(root)),
            "TERM": "xterm", "NO_COLOR": "1", "LC_ALL": "C.UTF-8"}


def parse_help(help_text):
    commands, flags = {}, set()
    section = ""
    for line in help_text.splitlines():
        if line and not line[0].isspace() and line.endswith(":"):
            section = line[:-1]
        if section in {"Options", "Global options", "Flags", "Global Flags"}:
            match = re.match(r"^  +((?:-[\w], )?--[\w-]+|-[\w])\b", line)
            if match:
                flags.update(match[1].split(", "))
        elif section in {"Commands", "Available Commands", "Common commands", "Layout",
                         "Resources", "Automation", "Server", "Other", "Additional Commands", "Additional commands"}:
            match = re.match(r"^  ([\w-]+(?:, [\w-]+)*)(?: {2,}|$)", line)
            if match:
                name, *aliases = match[1].split(", ")
                commands.setdefault(name, set()).update(aliases)
    return commands, flags


def crawl(executable, env):
    queue, tree, spellings = deque([()]), {}, {}
    while queue:
        path = queue.popleft()
        proc = subprocess.run([executable, *path, "--help"], env=env, capture_output=True, text=True, timeout=10)
        if proc.returncode:
            raise RuntimeError(f"{executable} {' '.join(path)} --help: {proc.stderr}")
        commands, flags = parse_help(proc.stdout)
        tree[path] = sorted(flags)
        for name, aliases in sorted(commands.items()):
            child = (*path, name)
            queue.append(child)
            for spelling in {name, *aliases}:
                spellings[(*path, spelling)] = child
    return tree, spellings


def compare_help(rex, spot):
    rex_tree, rex_commands = rex
    spot_tree, spot_commands = spot
    def resolve(path):
        result = ()
        for name in path:
            result = spot_commands.get((*result, name))
            if result is None:
                return None
        return result

    return {
        "commands": {" ".join(path): resolve(path) is not None for path in sorted(rex_commands)},
        "flags": {f"{' '.join(path) or '<root>'} {flag}": flag in spot_tree.get(resolve(path), ())
                  for path, flags in rex_tree.items() for flag in flags},
    }


@contextlib.contextmanager
def foreground(binary, root, flags):
    root.mkdir(mode=0o700)
    env = env_for(root)
    socket = root / "s"
    endpoint = f"unix://{socket}"
    with (root / "server.log").open("wb") as log:
        server = subprocess.Popen([binary, "server", "run", "--listen", endpoint, "--restore=false", *flags],
                                  env=env, stdout=log, stderr=log)
        try:
            for _ in range(500):
                if socket.is_socket():
                    break
                if server.poll() is not None:
                    raise RuntimeError(f"server exited: {root / 'server.log'}")
                time.sleep(.02)
            else:
                raise RuntimeError(f"server socket not ready: {root / 'server.log'}")
            for product in ("rex", "spot"):
                runtime = root / product
                runtime.mkdir(mode=0o700, exist_ok=True)
                (runtime / "server.sock").symlink_to(socket)
            yield env, endpoint
        finally:
            if server.poll() is None:
                server.terminate()
                try:
                    server.wait(timeout=5)
                except subprocess.TimeoutExpired:
                    server.kill()
                    server.wait()


def workflows(client, server, root, flags=(), preview=False):
    rows = {}
    with foreground(server, root, flags) as (env, endpoint):
        def probe(name, args, check=lambda result: True, code=0, extra_env=None):
            try:
                proc = subprocess.run([client, "-S", endpoint, "--autostart=false", *args],
                                      env=env | (extra_env or {}), capture_output=True, text=True, timeout=4)
                try:
                    ok = (code is None and proc.returncode != 0 or proc.returncode == code) and bool(check(proc))
                except (KeyError, TypeError, IndexError, ValueError):
                    ok = False
                rows[name] = dict(ok=ok, code=proc.returncode, stdout=proc.stdout, stderr=proc.stderr)
                return proc
            except subprocess.TimeoutExpired:
                rows[name] = dict(ok=False, timeout=True)
                return None

        def has(text):
            return lambda p: text in p.stdout

        def member(key, expected):
            return lambda p: json.loads(p.stdout)[key] == expected

        def created_id(p, key):
            try:
                return json.loads(p.stdout)[key] if p and p.returncode == 0 else f"missing-{key}"
            except (KeyError, ValueError):
                return f"missing-{key}"

        probe("server-status-text", ("server", "status"), has("pid:"))
        probe("server-status-empty", ("server", "status", "--json"), member("session_count", 0))
        probe("server-start-elevated-linux", ("server", "start", "--elevated"),
              lambda p: "--elevated is for Windows only" in p.stderr, code=1)
        for subcommand in ("run", "start"):
            probe(f"server-{subcommand}-tailscale-tag-requires-node",
                  ("server", subcommand, "--tailscale-advertise-tag", "tag:test"),
                  lambda p: "--tailscale-advertise-tag requires --tailscale" in p.stderr, code=2)
            probe(f"server-{subcommand}-tailscale-bad-control-url",
                  ("server", subcommand, "--tailscale-control-url", "invalid"),
                  lambda p: "scheme must be http or https" in p.stderr, code=2)
        probe("server-start-tailscale-no-stdin",
              ("server", "start", "--tailscale", "--tailscale-auth-key-file", "-"),
              lambda p: "stdin) is not supported for a detached start" in p.stderr, code=2)
        probe("api-call-status", ("api", "call", "server.status"), member("session_count", 0))
        probe("api-describe-status", ("api", "describe", "server.status"), has("server.status"))
        probe("api-list-quiet", ("api", "list", "-q"), has("server.status\n"))
        probe("api-ls-alias", ("api", "ls", "-q"), has("server.status\n"))
        probe("api-list-json", ("api", "list", "--json"),
              lambda p: any(m["invoke"]["method"] == "server.status" for m in json.loads(p.stdout)["methods"]))
        probe("api-call-unknown", ("api", "call", "parity.unknown"), lambda p: "parity.unknown" in p.stderr, code=None)
        probe("whoami-json", ("whoami", "--json"), lambda p: isinstance(json.loads(p.stdout), dict))
        probe("version-json", ("version", "--json"), member("platform", "linux_" + os.uname().machine.replace("x86_64", "amd64").replace("aarch64", "arm64")))
        probe("help-color-always", ("--color=always", "version", "--help"), has("\x1b[1mUsage:\x1b[0m"))
        probe("help-color-never", ("version", "--color=never", "--help"),
              lambda p: "\x1b[" not in p.stdout and "Usage:" in p.stdout)
        probe("help-color-invalid", ("version", "--color=bad"),
              lambda p: "invalid color mode" in p.stderr, code=None)
        probe("verbose-count-json", ("-vv", "server", "status", "--json"), member("session_count", 0))
        if preview:
            probe("microphone-access-linux", ("microphone", "access"), lambda p: p.stdout.strip() == "unsupported")
            probe("microphone-install-linux", ("microphone", "install", "--from", "/nonexistent"),
                  lambda p: "only macOS needs" in p.stderr, code=1)
            probe("microphone-missing-wav", ("microphone", "send", str(root / "missing.wav")),
                  lambda p: "no such file or directory" in p.stderr, code=2)
            for flavor in ("microphone", "speaker"):
                probe(f"{flavor}-no-session", (flavor, "status"),
                      lambda p: "session target default not found: no sessions" in p.stderr, code=3)
            probe("device-policy-offline", ("server", "device-policy", "--json"),
                  lambda p: json.loads(p.stdout)["stores"][0]["state"] == "absent" and
                  json.loads(p.stdout)["anonymous"]["allowed"])
            probe("device-policy-check", ("server", "device-policy", "--check", "--json"),
                  lambda p: json.loads(p.stdout)["server"]["applies_policy"] and
                  json.loads(p.stdout)["server"]["endpoint"] == endpoint)
            probe("app-folder-found", ("app", str(root)), extra_env={"REX_APP": "/bin/true", "SPOT_APP": "/bin/true"})
            probe("app-no-packaged-client", ("app",), lambda p: "no packaged" in p.stderr, code=1,
                  extra_env={"REX_APP": "", "SPOT_APP": ""})
            probe("app-missing-folder", ("app", str(root / "missing")), lambda p: "does not exist" in p.stderr, code=2)
        probe("client-list-json", ("client", "ls", "--json"), lambda p: bool(json.loads(p.stdout)))
        probe("actions-json", ("actions", "--json"), lambda p: bool(json.loads(p.stdout)))

        def hosts_home(p, labels):
            value = json.loads(p.stdout)
            home = value["home"]
            return (home["this_machine"] and home["reached"] and
                    Path(home["endpoint"].removeprefix("unix://")).resolve() == root / "s" and
                    value["warnings"] == [] and [item["host"]["label"] for item in value["hosts"]] == labels)

        def stored_host(p):
            if not hosts_home(p, ["LocalTest"]):
                return False
            item, = json.loads(p.stdout)["hosts"]
            return (item["from"] == "home" and item["held"] is False and item["host"]["icon"] == "star" and
                    item["host"]["endpoints"] == ["127.0.0.1:7297"])

        probe("hosts-list-empty", ("hosts", "list", "--json"), lambda p: hosts_home(p, []))
        probe("hosts-add", ("hosts", "add", "LocalTest", "127.0.0.1:7297", "--icon", "star"))
        probe("hosts-list-stored", ("hosts", "list", "--json"), stored_host)
        probe("hosts-remove", ("hosts", "remove", "LocalTest"))
        probe("hosts-list-removed", ("hosts", "--json"), lambda p: hosts_home(p, []))
        probe("config-check", ("config", "check", "--json"), lambda p: isinstance(json.loads(p.stdout), dict))
        probe("config-reload", ("config", "reload", "--json"), lambda p: isinstance(json.loads(p.stdout), dict))
        for shell in ("bash", "zsh", "fish", "powershell", "nu"):
            probe(f"completion-{shell}", ("completion", shell), lambda p: len(p.stdout) > 100)

        new = probe("new-shell-env-window", ("new", "main", "--window", "home", "--json", "--shell=none",
                    "--env", "PARITY_MARK=fixture", "--cwd", str(root), "--", "sh", "-c",
                    'printf "ready:%s:%s\\n" "$PARITY_MARK" "${PWD##*/}"; cat'),
                    lambda p: json.loads(p.stdout)["session_id"].startswith("session:"))
        session = created_id(new, "session_id")
        try:
            initial, = json.loads(new.stdout)["initial_windows"]
            window, block = initial["window_id"], initial["block_ids"][0]
        except (AttributeError, KeyError, TypeError, ValueError, IndexError):
            window, block = "missing-window", "missing-block"
        s = ("-s", session)
        b = (*s, "-b", block)
        probe("ls-json", ("ls", "--json"), has(session))
        probe("list-alias", ("list",), has("main"))
        probe("ls-quiet-full", ("ls", "-q", "--short=false"), has(session))
        probe("session-list-alias", ("session", "list"), has("main"))
        probe("session-inspect", ("session", "inspect", session), has("main"))
        probe("session-rename", ("session", "rename", session, "renamed"))
        probe("session-list-renamed", ("session", "ls"), has("renamed"))
        probe("window-list", ("window", "ls", *s, "--json"), has(window))
        probe("window-inspect", ("window", "inspect", *s, window), has(window))
        probe("window-rename", ("window", "rename", *s, window, "original"))
        probe("window-list-renamed", ("window", "list", *s), has("original"))
        probe("block-list", ("block", "list", *s, "--json"), has(block))
        if preview:
            probe("block-list-local", ("block", "list", *s, "--local", "--json"), has(block))
            probe("block-list-unknown-host", ("block", "list", *s, "--host", "missing"),
                  lambda p: 'the server has no host "missing"' in p.stderr, code=3)
            probe("block-list-conflicting-filters", ("block", "list", *s, "--host", "missing", "--local"),
                  lambda p: "group [host local]" in p.stderr, code=2)
            probe("block-list-filter-add-host", ("hosts", "add", "OtherTest", "127.0.0.1:7297"))
            probe("block-list-other-host", ("block", "list", *s, "-H", "othertest", "--json"), member("blocks", []))
            for name, prefix, suffix in (
                ("new", ("new", "remote"), ("--", "sleep", "60")),
                ("session-new", ("session", "new", "remote"), ("--", "sleep", "60")),
                ("run", ("run", *s, "--wait"), ("--", "sleep", "60")),
                ("split", ("split", *s), ()),
                ("window-new", ("window", "new", *s), ("remote",)),
                ("block-new", ("block", "new", *s), ("com.superlogical.terminal.shell",)),
            ):
                probe(f"{name}-missing-host", (*prefix, "-H", "missing", *suffix),
                      lambda p: not p.stdout and 'the server has no host "missing"' in p.stderr, code=3)
                probe(f"{name}-unreached-host", (*prefix, "--host", "OtherTest", *suffix),
                      lambda p: not p.stdout and 'cannot create the block on host "OtherTest"' in p.stderr and
                      "the host has not been reached" in p.stderr, code=1)
            probe("no-local-session-on-host-failure", ("ls", "--json"),
                  lambda p: [item["session_id"] for item in json.loads(p.stdout)["sessions"]] == [session])
            probe("block-list-filter-remove-host", ("hosts", "remove", "OtherTest"))
        probe("block-inspect", ("block", "inspect", *s, block), has(block))
        probe("block-rename", ("block", "rename", *s, block, "original"))
        probe("block-types", ("block", "types", "--json"), has("com.superlogical.terminal"))
        probe("capture-env-cwd", ("capture", *b, "--trim"), has(f"ready:fixture:{root.name}"))
        probe("send-text", ("send", *b, "linux-parity"))
        probe("send-key-enter", ("send-key", *b, "enter"))
        probe("capture-input", ("block", "capture", *b, "--trim"), has("linux-parity"))
        script = root / "action.lua"
        script.write_text('rex.action{name="sample", title="Sample", run=function(ctx) return {origin=ctx.origin} end}')
        probe("do-script-action", ("do", "-a", "sample", "--origin=palette", "--json", str(script)), member("origin", "palette"))
        start = time.monotonic()
        probe("do-script-listen-duration", ("do", "--all", "--for=120ms", "-e", 'rex.on("window_created", function() end)'),
              lambda p: time.monotonic() - start >= .10 and "listening: 1 handler, every session" in p.stderr)

        script.write_text('rex.on("window_created", function(_, ev) if ev.label == "event-failure" then '
                          'error("example handler failed") elseif ev.label == "event-success" then '
                          'print("listener continued"); rex.stop(0) end end)')
        for fail_fast in (False, True):
            errlog = root / f"script-{fail_fast}.log"
            args = ["do", *s, "--for=2s", *(["--fail-fast"] if fail_fast else []), str(script)]
            with errlog.open("w") as err:
                proc = subprocess.Popen([client, "-S", endpoint, "--autostart=false", *args], env=env, stderr=err,
                                        stdout=subprocess.PIPE, text=True)
                try:
                    for _ in range(100):
                        if "listening:" in errlog.read_text() or proc.poll() is not None:
                            break
                        time.sleep(.02)
                    for label in ("event-failure", "event-success"):
                        subprocess.run([client, "-S", endpoint, "--autostart=false", "window", "new", *s,
                                        label, "--", "sleep", "60"], env=env, capture_output=True, timeout=3)
                    stdout, _ = proc.communicate(timeout=4)
                finally:
                    if proc.poll() is None:
                        proc.kill()
                        proc.wait()
            stderr = errlog.read_text()
            rows[f"do-script-fail-fast-{fail_fast}"] = dict(
                ok=proc.returncode == int(fail_fast) and "example handler failed" in stderr and
                ("listener continued" in stdout) != fail_fast,
                code=proc.returncode, stdout=stdout, stderr=stderr)
        if preview:
            marker = root / "received"
            probe("submit-start-reader", ("new", "submit", "--shell=none", "--", "sh", "-c",
                                          'IFS= read -r line && printf "%s" "$line" > "$1"', "--", str(marker)))

            def submitted(_):
                for _ in range(50):
                    if marker.exists() and marker.read_text() == "entered":
                        return True
                    time.sleep(.02)
                return False

            probe("send-submit", ("block", "send", "-s", "submit", "--submit", "entered"), submitted)
        probe("block-call-size", ("block", "call", *b, "size"), has("columns"))
        probe("api-call-with-args", ("api", "call", "target.resolve", '{"queries":["renamed"],"kinds":["session"]}'),
              lambda p: json.loads(p.stdout)["results"][0]["target"]["session_id"] == session)
        probe("fwd-list-alias", ("fwd", "list", *s, "--json"), member("forwards", []))
        probe("wait-live-timeout", ("wait", *s, block, "--for", "80ms"), lambda p: "timed out" in p.stderr, code=1)

        second = probe("split-ratio-label", ("split", *b, "--split=below", "--ratio", "30", "--json",
                                           "--label", "second", "--", "sleep", "60"), member("anchor_id", block))
        try:
            other, = json.loads(second.stdout)["block_ids"]
        except (AttributeError, KeyError, TypeError, ValueError):
            other = "missing-other"
        probe("focus-block", ("focus", *s, other))
        probe("block-focus-alias", ("block", "focus", *s, block))
        probe("zoom-on", ("zoom", *b, "--on"))
        probe("zoom-off", ("block", "zoom", *b, "--off"))
        probe("swap-blocks", ("swap", *s, block, other))
        probe("move-block", ("move", *s, other, "right", block, "--ratio", "35"))
        probe("block-close", ("block", "close", *s, other))
        if preview:
            created = probe("block-new-preview-split", ("block", "new", *b, "-w", window, "--split=above",
                            "--ratio=30", "--focus=false", "--label=advanced", "--json",
                            "com.superlogical.terminal.shell", '{"command":["sleep","60"],"shell":"none"}'),
                            member("anchor_id", block))
            try:
                advanced, = json.loads(created.stdout)["block_ids"]
            except (AttributeError, KeyError, TypeError, ValueError):
                advanced = "missing-advanced"
            probe("block-new-preview-options", ("block", "inspect", *s, advanced), has("advanced"))
            probe("block-new-preview-close", ("block", "close", *s, advanced))
            probe("block-new-preview-bad-ratio", ("block", "new", "--ratio=0", "com.superlogical.terminal.shell"),
                  lambda p: "ratio must be between 1 and 99" in p.stderr, code=2)
        proc = probe("window-new-no-focus", ("window", "new", *s, "extra", "--focus=false", "--json",
                                             "--", "sleep", "60"), lambda p: json.loads(p.stdout)["window_id"].startswith("window:"))
        other_window = created_id(proc, "window_id")
        probe("window-focus", ("window", "focus", *s, other_window))
        probe("window-close", ("window", "close", *s, other_window))

        def child_result(expected):
            return lambda p: len(json.loads(p.stdout)["block_ids"]) == 1 and p.stderr == expected
        for subcommand, source, code, stderr in (("run", "exit 0", 0, ""),
                                                  ("run", "exit 2", 2, "Error: exit status 2\n"),
                                                  ("split", "sleep .1; exit 29", 29, "Error: exit status 29\n"),
                                                  ("run", "kill -TERM $$", 1, "Error: signal: terminated\n")):
            probe(f"{subcommand}-wait-{code}", (subcommand, *s, "--wait", "--json", "--shell=none", "--", "sh", "-c", source),
                  child_result(stderr), code=code)
        probe("run-wait-create-error", ("run", *s, "--wait", "--shell=none", "--", "/nonexistent/parity-command"),
              lambda p: not p.stdout and "parity-command" in p.stderr, code=1)
        probe("run-wait-bad-args", ("run", *s, "--wait"), lambda p: not p.stdout, code=None)
        probe("kill-session", ("session", "kill", session))
        probe("list-after-kill", ("ls", "--json"), lambda p: "renamed" not in p.stdout)
        if preview:
            probe("audio-session", ("new", "audio-test"))
            for flavor, action, backend, flags in (("microphone", "send", "pipe_source", ("--wait",)),
                                                   ("speaker", "record", "pipe_sink", ("--duration", "0s"))):
                probe(f"{flavor}-no-device", (flavor, "status", "-s", "audio-test"),
                      has(f"No {flavor} in this session yet"))
                probe(f"{flavor}-sound-server-unavailable", (flavor, action, "-", "-s", "audio-test", *flags),
                      lambda p: backend in p.stdout and "sound_server_unavailable" in p.stdout and "isn't ready" in p.stderr, code=1)
                probe(f"{flavor}-status-unavailable", (flavor, "status", "-s", "audio-test"),
                      lambda p: backend in p.stdout and "sound_server_unavailable" in p.stdout)
            probe("audio-session-kill", ("kill", "audio-test"))
    return rows


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    for binary in ("spot", "stable", "preview"):
        parser.add_argument(binary, type=lambda name: Path(name).resolve())
    parser.add_argument("--trace-dir", type=Path, required=True)
    args = parser.parse_args()
    root = Path(tempfile.mkdtemp(prefix="cli-", dir=args.trace_dir.resolve()))
    print(f"Evidence: {root}", flush=True)
    spot_help = crawl(args.spot, env_for(root))
    results, matched = {}, True
    for label, rex, flags in (("Stable", args.stable, ()), ("Preview", args.preview, ("--api-revision=57",))):
        rex_help = crawl(rex, env_for(root))
        help_rows = compare_help(rex_help, spot_help)
        preview = label == "Preview"
        behavior = {"rex": workflows(rex, rex, root / f"{label[0]}r", preview=preview),
                    "interop": workflows(rex, args.spot, root / f"{label[0]}i", flags, preview),
                    "spot": workflows(args.spot, args.spot, root / f"{label[0]}s", flags, preview)}
        baseline = {row for row, result in behavior["rex"].items() if result["ok"]}
        counts = [f"help {kind} {sum(rows.values())}/{len(rows)}" for kind, rows in help_rows.items()]
        for name in ("interop", "spot"):
            failed = sorted(row for row in baseline if not behavior[name][row]["ok"])
            counts.append(f"{name} workflows {len(baseline) - len(failed)}/{len(baseline)}")
            if failed:
                print(f"{label} {name} workflow differences: {', '.join(failed)}", flush=True)
            matched &= not failed
        unqualified = sorted(behavior["rex"].keys() - baseline)
        if unqualified:
            print(f"{label} baseline probes not qualified: {', '.join(unqualified)}", flush=True)
        print(f"{label}: {'; '.join(counts)}", flush=True)
        matched &= all(all(rows.values()) for rows in help_rows.values())
        results[label] = dict(help=help_rows, behavior=behavior)
    (root / "results.json").write_text(json.dumps(results, indent=2) + "\n")
    return 0 if matched else 1


if __name__ == "__main__":
    raise SystemExit(main())
