"""Probe the copied native Rex binary in a private work root; never use endpoint discovery."""
import argparse
import base64
import contextlib
import hashlib
import http.client
import http.server
import json
import os
import re
import select
import shlex
import shutil
import socket
import subprocess
import sys
import tempfile
import threading
import time
from collections import Counter
from concurrent.futures import ThreadPoolExecutor
from importlib.util import module_from_spec, spec_from_file_location
from pathlib import Path
from urllib.parse import urlsplit
from uuid import uuid4

ROOT = Path(os.environ.get("SPOT_REX_MAP", Path(__file__).resolve().parents[3] / "rex-map"))
QUEUE = ROOT / "spec/test-queue.md"
SECTIONS = {"CLI", "API coverage candidates", "Events", "Lua coverage candidates"}
result_spec = spec_from_file_location("queue_results", Path(__file__).with_name("queue-results.py"))
results = module_from_spec(result_spec)
result_spec.loader.exec_module(results)
ANNOTATION = results.ANNOTATION
row_id = results.row_id
control_spec = spec_from_file_location("fixture_control", Path(__file__).with_name("fixture-control.py"))
control = module_from_spec(control_spec)
control_spec.loader.exec_module(control)
data_wire_spec = spec_from_file_location("data_wire", ROOT / "spec/data-wire.py")
data_wire = module_from_spec(data_wire_spec)
data_wire_spec.loader.exec_module(data_wire)


def wait_for_log_record(stream, captured, start, matches, timeout=2):
    deadline = time.monotonic() + timeout
    while True:
        while (end := captured.find(b"\n", start)) != -1:
            if matches(captured[start:end]):
                return end + 1
            start = end + 1
        remaining = deadline - time.monotonic()
        if remaining <= 0 or not select.select([stream], [], [], remaining)[0]:
            return None
        chunk = os.read(stream.fileno(), 8192)
        if not chunk:
            return None
        captured.extend(chunk)


def wait_for_value(read, matches, timeout):
    deadline = time.monotonic() + timeout
    while True:
        value = read()
        if matches(value) or (remaining := deadline - time.monotonic()) <= 0:
            return value
        time.sleep(min(.05, remaining))


def rows():
    section = ""
    for line in QUEUE.read_text().splitlines():
        if line.startswith("## "):
            section = line[3:]
        if section in SECTIONS and line.startswith("- **"):
            yield section, ANNOTATION.sub("", line)


class Fixture:
    request_timeout = 8
    process_timeout = 15
    server_brand = "Rex"

    def __init__(self, binary, path, trace):
        self.binary, self.path, self.trace = binary, path, trace
        for name in ("home", "state", "config", "cache", "data", "tmp"):
            (path / name).mkdir()
        self.env = {"HOME": str(path / "home"), "TMPDIR": str(path / "tmp"),
                    "PATH": "/usr/bin:/bin", "TERM": "xterm", "LC_ALL": "en_US.UTF-8"}
        self.env.update({f"XDG_{x.upper()}_HOME": str(path / x) for x in ("state", "config", "cache", "data")})
        self.sock = path / "s"
        self.endpoint = "unix://" + str(self.sock)
        self.config = path / "config/fixture.lua"
        self.config.write_text("-- Private queue fixture\n")
        self.calls = []

    def argv(self, *args):
        return [str(self.binary), "-S", self.endpoint, "--autostart=false", "--timeout", f"{self.request_timeout}s", *args]

    def call(self, *args):
        try:
            p = subprocess.run(self.argv(*args), cwd=self.path, env=self.env, capture_output=True, text=True, timeout=self.process_timeout)
            r = {"args": args, "exit": p.returncode, "stdout": p.stdout, "stderr": p.stderr}
        except subprocess.TimeoutExpired as e:
            r = {"args": args, "exit": None, "stdout": (e.stdout or b"").decode(errors="replace"),
                 "stderr": "fixture timeout"}
        self.calls.append(r)
        return r

    def api(self, method, /, **args):
        return self.call("api", "call", method, json.dumps(args))

    def parse(self, result):
        if result["exit"] != 0:
            return None
        try:
            return json.loads(result["stdout"])
        except ValueError:
            return None

    def setup(self):
        self.label = "queue"
        self.session = self.parse(self.call("new", self.label, "--json", "--shell=none", "--", "/bin/cat"))
        assert self.session, self.calls[-1]
        self.sid = self.session["session_id"]
        self.win = self.session["initial_windows"][0]["window_id"]
        self.block = self.session["initial_windows"][0]["block_ids"][0]

    @contextlib.contextmanager
    def server(self, *options, setup=True):
        with self.trace.open("w") as log:
            p = subprocess.Popen([self.binary, "server", "run", "--listen", self.endpoint, "--state-dir",
                                  self.path / "state", "--config", self.config, "--restore=false", *options],
                                 cwd=self.path, env=self.env, stdout=log, stderr=log)
            try:
                for _ in range(100):
                    if p.poll() is not None:
                        raise RuntimeError(f"fixture server exited: {p.returncode}; see {self.trace}")
                    if self.sock.is_socket():
                        break
                    time.sleep(.05)
                else:
                    raise RuntimeError("private socket never appeared")
                if setup:
                    self.setup()
                yield p
            finally:
                if p.poll() is None:
                    p.terminate()
                    try:
                        p.wait(timeout=5)
                    except subprocess.TimeoutExpired:
                        p.kill()
                        p.wait()


def expect(f, r, check, detail):
    if r["exit"] == 0 and check(r):
        return "pass", detail
    if re.search(r"unknown (?:flag|command)|not implemented", r["stderr"], re.I):
        return "differs-from-docs", "Documented spelling or behavior rejected by the tested build."
    return "fail", "Expected assertion did not hold: " + detail


def cli(f, signature, flag):
    name = " ".join(re.match(r"rex(?: [a-z][a-z0-9-]*)+", signature)[0].split()[1:])
    if name.startswith(("server install", "server uninstall", "server login", "login-server", "shared-server", "server service")):
        return "platform-only", "Needs supported Linux/Windows service or package fixture."
    if name in {"app", "open"} or name.startswith(("microphone", "speaker")):
        return "requires-client", "Cannot exercise native application or device integration from headless fixture."
    option = re.search(r"--[a-z][\w-]*", flag)
    option = option[0] if option else flag
    if option == "--elevated":
        return "platform-only", "Windows-only administrator rights behavior."
    if option == "--tailscaled-socket" or option == "--tailnet-allow-identified":
        return "requires-client", "Needs a disposable tailscaled LocalAPI daemon and distinct authenticated caller identities."
    if (name in {"server run", "server start"} and option.startswith("--tailscale")) or (
            name.startswith("server tailscale ") and name != "server tailscale off"):
        return "requires-client", "Needs an isolated tailnet and control plane to assert enrollment, identity, policy or pairing without contacting a live account."
    if name in {"terminfo host install", "terminfo host forget"}:
        return "requires-client", "Needs a disposable SSH service and a successful host install to populate the private host cache."
    groups = {"forward": ("new", "close"), "session": ("new", "ls"), "window": ("new", "move"),
              "block": ("call", "capture"), "client": ("ls", "inspect"), "api": ("list", "call"),
              "server": ("run", "stop"), "server tailscale": ("on", "off"), "config": ("check", "reload"),
              "completion": ("bash", "zsh"), "terminfo": ("setup", "status"),
              "terminfo host": ("install", "forget"), "skill": ("setup", "status")}
    if not option and name in groups:
        help_text = f.call(*name.split(), "--help")
        return expect(f, f.call(*name.split()), lambda x: x["stdout"] == help_text["stdout"] and
                      "Commands:" in x["stdout"] and all(re.search(r"^  " + cmd + r"[,\s]", x["stdout"], re.M)
                                                        for cmd in groups[name]),
                      "Bare command prints the matching command-group help and subcommands.")
    if name == "version" and option in {"--client", "--color"}:
        expected = f.parse(f.call("version", "--json"))
        opts = [option, "never" if option == "--color" else "queue-unused-client"]
        return expect(f, f.call("version", *opts, "--json"), lambda x: bool(expected) and f.parse(x) == expected
                      and "\x1b" not in x["stdout"],
                      "Accepts the global option while retaining the local version and JSON output.")
    if name in {"send", "block send"} and option == "--submit":
        marker = "queue-submit"
        r = f.call(*name.split(), "-s", f.sid, "--submit", marker)
        time.sleep(.15)
        return expect(f, r,
                      lambda _: f.call("capture", "-s", f.sid, "--trim")["stdout"].count(marker) == 2,
                      "The terminal echoes text, then cat repeats it after Enter.")
    if name == "api list" and option in {"--quiet", "--json"}:
        help_doc = f.parse(f.api("help.all")) or {}
        r = f.call("api", "list", option)
        if option == "--json":
            return expect(f, r, lambda x: bool(help_doc.get("methods")) and
                          all((f.parse(x) or {}).get(key) == help_doc[key] for key in ("methods", "block_types")) and
                          (f.parse(x) or {}).get("http", {}).get("help_path") == "/api/help",
                          "JSON includes the private server's exact API inventories plus its HTTP help paths.")
        required = {item["name"] for item in help_doc.get("methods", [])}
        return expect(f, r, lambda x: bool(required) and required <= set(x["stdout"].splitlines()),
                      "Every control method is printed as a bare name on its own line.")
    if name == "api describe" and option == "--json":
        help_doc = f.parse(f.api("help.all")) or {}
        descriptor = next((m for m in help_doc.get("methods", []) if m["name"] == "session.view"), None)
        return expect(f, f.call("api", "describe", "session.view", option),
                      lambda x: descriptor is not None and f.parse(x) == descriptor,
                      "JSON equals the exact session.view descriptor from help.all.")
    if name == "api call" and option == "--session":
        return expect(f, f.call("api", "call", option, f.sid, "session.view", "{}"),
                      lambda x: (f.parse(x) or {}).get("active_window_id") == f.win,
                      "Session selector supplies the missing attachment and returns its window.")
    if name in {"window inspect", "block inspect"} and option in {"--session", "--window"}:
        args = ["-s", f.sid]
        if option == "--window":
            args += ["-w", f.win]
        result = f.call(*name.split(), *args, "--json")
        return expect(f, result, lambda x: (f.win if name.startswith("window") else f.block) in x["stdout"],
                      "Selected session or window returns the exact fixture target.")
    if name == "block call" and option in {"--block", "--session", "--window"}:
        selector = {"--block": f.block, "--session": f.sid, "--window": f.win}
        r = f.call("block", "call", option, selector[option], "size")
        expected = f.parse(f.api("com.superlogical.terminal.size", session_id=f.sid, block_id=f.block, args={}))
        return expect(f, r, lambda x: bool(expected and expected.get("columns") and f.parse(x) == expected),
                      "The selected block's size equals the explicit API readback.")
    if name == "block new" and not option:
        response = f.call("block", "new", "com.superlogical.fs.fs")
        block = re.search(r"block:[a-z0-9-]+", response["stdout"])
        if not block:
            return expect(f, response, lambda _: False, "Returns the created block ID.")
        bid = block[0]
        try:
            return expect(f, response, lambda _: "com.superlogical.fs.fs" in
                          f.api("session.describe_block", session_id=f.sid, block_id=bid)["stdout"],
                          "The returned block ID refers to a filesystem block in the private session.")
        finally:
            f.api("block.close", session_id=f.sid, block_id=bid)
    if name in {"capture", "block capture"} and option == "--unwrap":
        marker = "ABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789"
        created = f.parse(f.call("run", "-s", f.sid, "--json", "--shell=none", "--keep-open",
                                 "--focus=false", "--", "/bin/cat")) or {}
        bid = next(iter(created.get("block_ids", [])), None)
        if not bid:
            return "fail", "Could not create the disposable terminal."
        try:
            resize = f.api("com.superlogical.terminal.resize", session_id=f.sid, block_id=bid,
                           args={"columns": 20, "rows": 10})
            f.call("send", "-b", bid, marker + "\n")
            time.sleep(.12)
            plain = f.call(*name.split(), "-b", bid, "--trim")
            wrapped = f.call(*name.split(), "-b", bid, "--trim", "--unwrap")
            return expect(f, wrapped, lambda x: resize["exit"] == 0 and plain["exit"] == 0 and
                          marker not in plain["stdout"] and marker in x["stdout"].splitlines(),
                          "Joins a soft wrap in a 20-column terminal into the original marker.")
        finally:
            f.api("block.close", session_id=f.sid, block_id=bid)
    if name in {"window rename", "block rename"} and option in {"--session", "--window"}:
        window = name.startswith("window")
        label = "queue-renamed-" + str(time.monotonic_ns())
        target = f.win if window else f.block
        r = f.call(*name.split(), "-s", f.sid, *(["-w", f.win] if option == "--window" else []), target, label)
        getter = "session.view" if window else "session.list_blocks"
        return expect(f, r, lambda _: label in f.api(getter, session_id=f.sid)["stdout"],
                      "Read back the exact label in the selected session.")
    if name in {"session move", "window move"}:
        return move_fixture(f, name, option)
    if name in {"forward new", "forward ls", "forward close"}:
        return forward_fixture(f, name, option)
    if name in {"forward open", "forward share"}:
        return forward_http_fixture(f, name, option)
    if name == "forward ssh-agent":
        return agent_fixture(f, option)
    if name == "hosts" or name.startswith("hosts "):
        return hosts_fixture(f, name, option)
    if name == "keymap" and option == "--request":
        request = f.path / "keymap-request.json"
        payload = {"actions": [{"name": "queue.fixture", "kind": "client"}]}
        request.write_text(json.dumps(payload))
        expected = f.parse(f.api("client.keymap", **payload))
        r = f.call("keymap", "--request", str(request), "--json")
        return expect(f, r, lambda x: expected is not None and f.parse(x) == expected,
                      "The file request produces the same keymap as the explicit control request.")
    if name == "block stream":
        r = f.call("block", "stream", f.block)
        return expect(f, r, lambda x: bool(x["stdout"]), "The live block yields bytes through the stream command.")
    if name in {"server run", "server start"} and option in {"--allow-anonymous", "--websocket-origin-pattern"}:
        return listener_fixture(f, name, option)
    if name == "server run" and option in {"--exit-empty", "--restore", "--log-format", "--log-level", "--log-max-size"}:
        return foreground_fixture(f, option)
    if name == "server start" and option in {"", "--extra-listen", "--socket-mode", "--state-dir",
                                            "--restore", "--config", "--env", "--json", "--max-sessions",
                                            "--max-blocks", "--max-windows", "--max-panes",
                                            "--log-format", "--log-level", "--log-max-size"}:
        return detached_fixture(f, name, option)
    if name in {"server logs", "server stop"} and (name == "server logs" or option in {"--discard", "--state-dir"}):
        return detached_fixture(f, name, option)
    if name == "events" and option in {"", "--json", "--all", "--session"}:
        return stream_fixture(f, option)
    if name == "do" and option == "--fail-fast":
        code = """rex.on('window_created', function(ctx, event)
          if event.label=='queue-handler-failure' then error('queue-handler-failure') end
          if event.label=='queue-handler-second' then print('queue-handler-second'); rex.stop(0) end
        end)"""
        def probe(fast):
            args = ["do", "-s", f.sid, *(["--fail-fast"] if fast else []), "-e", code]
            proc = subprocess.Popen(f.argv(*args), cwd=f.path, env=f.env,
                                    stdout=subprocess.PIPE, stderr=subprocess.PIPE, text=True)
            try:
                time.sleep(.3)
                for label in ("queue-handler-failure", "queue-handler-second"):
                    result = f.api("session.new_window", session_id=f.sid, window_label=label, layout=fixture_layout())
                    window = (f.parse(result) or {}).get("window_id")
                    if window:
                        f.api("session.close_window", session_id=f.sid, window_id=window)
                    time.sleep(.15)
                try:
                    out, err = proc.communicate(timeout=2)
                except subprocess.TimeoutExpired:
                    proc.terminate()
                    out, err = proc.communicate(timeout=3)
            finally:
                if proc.poll() is None:
                    proc.kill()
                    proc.wait()
            f.calls.append(dict(args=args, exit=proc.returncode, stdout=out, stderr=err))
            return proc.returncode, out, err
        without, with_flag = probe(False), probe(True)
        ok = (without[0] == 0 and "queue-handler-second" in without[1] and with_flag[0] == 1 and
              "queue-handler-second" not in with_flag[1] and "queue-handler-failure" in with_flag[2])
        return ("pass" if ok else "fail"), "The errored handler stops the flagged stream, while the control reaches the second handler."
    if name in {"skill setup", "skill status", "skill remove"}:
        return skill_fixture(f, name, option)
    if name in {"terminfo setup", "terminfo remove", "terminfo status", "terminfo host ls"}:
        return terminfo_fixture(f, name, option)
    if name in {"client ls", "client inspect"} and option in {"", "--session", "--all", "--quiet", "--short", "--json"}:
        watcher = subprocess.Popen(f.argv("events", "--all", "--json"), cwd=f.path, env=f.env,
                                   stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL)
        try:
            deadline = time.monotonic() + 1.5
            watcher_id = None
            while time.monotonic() < deadline and not watcher_id:
                data = f.parse(f.api("client.list")) or {}
                watcher_id = next((c.get("client_id") for c in data.get("clients", [])
                                   if c.get("principal", {}).get("pid") == watcher.pid), None)
                if not watcher_id:
                    time.sleep(.05)
            if not watcher_id:
                return "fail", "Could not identify the temporary event client."
            if name == "client inspect":
                r = f.call("client", "inspect", watcher_id, *([option] if option else []))
                return expect(f, r, lambda x: (f.parse(x) or {}).get("client", {}).get("client_id") == watcher_id
                              if option else watcher_id in x["stdout"], "Inspects the exact disposable event client.")
            lookup = ["client", "ls", "--all", "--short=false"]
            if option == "--session":
                included = f.call(*lookup)
                r = f.call(*lookup, option, f.sid)
                return expect(f, r, lambda x: watcher_id in included["stdout"] and watcher_id not in x["stdout"],
                              "Filters out the client that is not attached to this session.")
            if option == "--all":
                return expect(f, f.call(*lookup), lambda x: watcher_id in x["stdout"],
                              "Includes the CLI event watcher.")
            if option in {"--quiet", "--short"}:
                if option == "--quiet":
                    return expect(f, f.call(*lookup, "--quiet"), lambda x: watcher_id in x["stdout"].splitlines(),
                                  "Quiet output contains the exact full client ID on its own line.")
                r = f.call("client", "ls", "--all", "--short")
                return expect(f, r, lambda x: any(line.split()[-1:] == [watcher_id[-6:]]
                              for line in x["stdout"].splitlines()),
                              "Formatted short output contains the truncated fixture client ID.")
        finally:
            if watcher.poll() is None:
                watcher.terminate()
            watcher.wait(timeout=3)
    if name == "server run" and option in {"--max-blocks", "--max-windows", "--max-panes", "--no-fs"}:
        with tempfile.TemporaryDirectory(prefix="q", dir=f.path.parent) as path:
            child = Fixture(f.binary, Path(path), f.trace.with_name("server-run" + option + ".log"))
            with child.server(option, *(["1"] if option != "--no-fs" else [])):
                if option == "--no-fs":
                    r = child.call("block", "types", "--json")
                    copy = child.call("cp", ":/nonexistent", str(child.path / "output"))
                    status = expect(child, r, lambda x: "com.superlogical.terminal" in x["stdout"] and
                                    "com.superlogical.fs.fs" not in x["stdout"] and copy["exit"] != 0,
                                    "The filesystem flavor is absent and copy is unavailable.")
                else:
                    action = ("split", "-s", child.sid) if option == "--max-panes" else ("run", "-s", child.sid)
                    r = child.call(*action, "--json", "--shell=none", "--", "/bin/cat")
                    view = child.parse(child.api("session.view", session_id=child.sid)) or {}
                    wanted = option.removeprefix("--max-")
                    status = (("pass", f"One {wanted} allowed; second rejected without changing the fixture view.")
                              if r["exit"] == 1 and re.search(r"maximum|limit", r["stderr"], re.I)
                              and wanted.rstrip("s") in r["stderr"].lower()
                              and len(view.get("windows", [])) == 1
                              and len(set(re.findall(r"block:[0-9a-f-]+", json.dumps(view)))) == 1
                              else ("fail", f"Did not verify rejection at the private {wanted} limit."))
                f.calls.extend(child.calls)
                return status
    if name == "cp" and option in {"--progress", "--session"}:
        source = f.path / ("copy-source-" + option[2:])
        dest = f.path / ("copy-dest-" + option[2:])
        source.write_bytes(b"Rex private transfer\n" * 256)
        args = [option, f.sid] if option == "--session" else [option]
        return expect(f, f.call("cp", *args, ":" + str(source), str(dest)),
                      lambda _: dest.is_file() and dest.read_bytes() == source.read_bytes(),
                      "Transfer with the selected option reproduced the exact bytes (not an interactive progress display test).")
    if name == "server device-policy" and option in {"", "--json"}:
        r = f.call("server", "device-policy", *([option] if option else []))
        return expect(f, r, lambda x: isinstance(f.parse(x), dict) if option else bool(x["stdout"].strip()),
                      "Read-only policy query returns the requested representation.")
    if name == "version" and option == "--verbose":
        version = f.parse(f.call("version", "--json")) or {}
        r = f.call("version", "-v")
        return expect(f, r, lambda x: isinstance(version.get("api_revision"), int) and
                      f'api: revision {version["api_revision"]}' in x["stdout"] and "commit:" in x["stdout"],
                      "Verbose output reports the binary's revision and commit.")
    if name == "server run" and option in {"", "--listen", "--extra-listen", "--socket-mode",
                                          "--state-dir", "--config", "--max-sessions"}:
        with tempfile.TemporaryDirectory(prefix="q", dir=f.path.parent) as path:
            child = Fixture(f.binary, Path(path), f.trace.with_name(f"server-run{option}.log"))
            extra = child.path / "extra"
            opts = {"--extra-listen": [option, "unix://" + str(extra)],
                    "--socket-mode": [option, "0660"], "--max-sessions": [option, "1"]}.get(option, [])
            if option == "--config":
                child.config.write_text('rex.bind("ctrl+shift+q","pane.split")\n')
            with child.server(*opts):
                r = child.call("server", "status", "--json")
                value = child.parse(r) or {}
                ok = value.get("endpoint") == child.endpoint
                if option == "--extra-listen":
                    child.endpoint = "unix://" + str(extra)
                    ok = ok and extra.is_socket() and child.call("ls", "--json")["exit"] == 0
                elif option == "--socket-mode":
                    ok = ok and child.sock.stat().st_mode & 0o777 == 0o660
                elif option == "--state-dir":
                    ok = ok and any((child.path / "state").iterdir())
                elif option == "--config":
                    ok = ok and "ctrl+shift+q" in child.call("keymap", "--json")["stdout"].lower()
                elif option == "--max-sessions":
                    rejected = child.call("new", "second", "--json", "--shell=none", "--", "/bin/cat")
                    ok = ok and rejected["exit"] != 0 and "maximum of 1 sessions" in rejected["stderr"].lower()
                f.calls.extend(child.calls)
                return expect(f, r, lambda _: ok, f"Independent private server confirms {option or 'foreground startup'} by readback.")
    if name == "server tailscale off" and option in {"", "--json"}:
        r = f.call(*name.split(), *([option] if option else []))
        status = f.parse(f.call("server", "status", "--json")) or {}
        return expect(f, r, lambda _: status.get("tailscale", {}).get("state") == "disabled" and
                      (option != "--json" or (f.parse(r) or {}).get("state") == "disabled"),
                      "Turning off an already-disabled fixture node is idempotent; no Tailnet sign-in.")
    if name == "server stop" and option in {"", "--if-idle"}:
        with tempfile.TemporaryDirectory(prefix="q", dir=f.path.parent) as path:
            child = Fixture(f.binary, Path(path), f.trace.with_name(f"server-stop{option}.log"))
            with child.server() as proc:
                if option == "--if-idle":
                    refused = child.call("server", "stop", option)
                    ready = proc.poll() is None and child.sock.is_socket()
                    removed = child.api("session.destroy", session_id=child.sid)
                    idle = refused["exit"] == 1 and "session" in refused["stderr"] and ready and removed["exit"] == 0
                else:
                    idle = True
                r = child.call("server", "stop", *([option] if option else []))
                stopped = False
                if r["exit"] == 0:
                    try:
                        stopped = proc.wait(timeout=child.request_timeout) == 0
                    except subprocess.TimeoutExpired:
                        pass
                f.calls.extend(child.calls)
                return expect(f, r, lambda _: idle and stopped and not child.sock.exists(),
                              "Stops its private server, after refusing a session that is not idle when requested.")
    if name in {"move", "block move", "swap", "block swap"} and option in {"", "--ratio", "--session", "--window"}:
        second = f.parse(f.call("split", "-s", f.sid, "--json", "--shell=none", "--focus=false",
                                "--", "/bin/cat")) or {}
        other = next(iter(second.get("block_ids", [])), None)
        if not other:
            return "fail", "Could not split the fixture terminal."
        def position(bid):
            view = f.parse(f.api("session.view", session_id=f.sid)) or {}
            window = next((w for w in view.get("windows", []) if w["window_id"] == f.win), {})
            def locate(node):
                if isinstance(node, dict):
                    if node.get("block_id") == bid and "rect" in node:
                        return node["rect"]
                    return next((rect for child in node.values() if (rect := locate(child))), None)
                if isinstance(node, list):
                    return next((rect for child in node if (rect := locate(child))), None)
                return None
            return locate(window.get("layers", []))
        try:
            selectors = {"--session": ["-s", f.sid], "--window": ["-w", f.win],
                         "--ratio": ["--ratio", "35"]}.get(option, [])
            if name.endswith("swap"):
                first_position, second_position = position(f.block), position(other)
                r = f.call(*name.split(), *selectors, f.block, other)
                return expect(f, r, lambda _: bool(first_position and second_position) and
                              position(f.block) == second_position and position(other) == first_position,
                              "Both terminal rectangles trade places.")
            r = f.call(*name.split(), *selectors, other, "above", f.block)
            def moved(_):
                anchor, target = position(f.block), position(other)
                return bool(anchor and target and target[1] < anchor[1] and
                            (option != "--ratio" or abs(target[3] / (target[3] + anchor[3]) - .35) < .02))
            return expect(f, r, moved, "Moved the split above the anchor with the requested ratio.")
        finally:
            f.api("block.close", session_id=f.sid, block_id=other)
    if name == "resize" and not option:
        def size():
            return f.parse(f.api("com.superlogical.terminal.size", session_id=f.sid, block_id=f.block, args={}))
        before = size()
        result = f.call("resize", f.block)
        return expect(f, result, lambda _: bool(before and (after := size()) and
                      (before["columns"], before["rows"]) != (after["columns"], after["rows"])),
                      "The terminal dimensions change after the resize operation.")
    if name in {"send", "block send", "capture", "block capture"} and option in {"", "--block", "--session", "--window", "--trim", "--format"}:
        sending = name.endswith("send")
        selector = {"--block": ["--block", f.block], "--session": ["--session", f.sid],
                    "--window": ["--window", f.win]}.get(option, [])
        marker = f"queue-marker-{time.monotonic_ns()}"
        capture_args = ["capture", "-s", f.sid, "-b", f.block, "--trim"]
        if sending:
            r = f.call(*name.split(), *selector, marker + "\n")
            time.sleep(.1)
            return expect(f, r, lambda _: marker in f.call(*capture_args)["stdout"],
                          "Exact marker reached the expected terminal.")
        setup = f.call("send", "-s", f.sid, "-b", f.block, marker + "\n")
        if setup["exit"] != 0:
            return "fail", "Could not write the fixture marker."
        time.sleep(.1)
        args = selector + (["--trim"] if option == "--trim" else ["--format", "html"] if option == "--format" else [])
        return expect(f, f.call(*name.split(), *args),
                      lambda r: marker in r["stdout"] and (option != "--format" or "<" in r["stdout"])
                      and (option != "--trim" or not r["stdout"].endswith("\n\n")),
                      "Capture contains the fixture marker and matches the requested format or trimming.")
    if name == "run" and option in {"--json", "--wait", "--label", "--session", "--shell"}:
        child = ["/bin/sh", "-c", "exit 7"] if option == "--wait" else ["/bin/cat"]
        extra = ["--wait"] if option == "--wait" else ["--label", "queue-run"] if option == "--label" else []
        r = f.call("run", "-s", f.sid, "--json", "--shell=none", "--focus=false", *extra, "--", *child)
        if option == "--wait":
            return ("pass", "Child exit 7 propagated after a creation result.") if r["exit"] == 7 and r["stdout"].strip() else ("fail", "Missing creation result or child exit status.")
        def created(response):
            result = f.parse(response) or {}
            block_ids = result.get("block_ids", [])
            if len(block_ids) != 1:
                return False
            bid = block_ids[0]
            block = f.parse(f.api("session.describe_block", session_id=f.sid, block_id=bid)) or {}
            return block.get("block", {}).get("block_id") == bid and (option != "--label" or block["block"]["label"] == "queue-run")
        return expect(f, r, created, "The named session contains the created terminal and requested label.")
    if name == "ls" and option in {"--json", "--quiet", "--short"}:
        if option == "--json":
            return expect(f, f.call("ls", option), lambda r: any(s["session_id"] == f.sid for s in (f.parse(r) or {}).get("sessions", [])), "JSON list includes the exact fixture session.")
        if option == "--quiet":
            return expect(f, f.call("ls", option, "--short=false"), lambda r: f.sid in r["stdout"].splitlines(), "Quiet output contains the full session ID alone.")
        return expect(f, f.call("ls", "--short=false"), lambda r: f.sid in r["stdout"] and f.sid not in f.call("ls", "--short=true")["stdout"], "Explicit false keeps full IDs, true abbreviates them.")
    list_targets = {"session ls": f.sid, "window ls": f.win, "block ls": f.block}
    if name in list_targets and option in {"--quiet", "--short", "--session", "--window", "--all"}:
        target = list_targets[name]
        selector = {"--session": ["-s", f.sid], "--window": ["-w", f.win, "-s", f.sid],
                    "--all": ["--all"]}.get(option, [])
        if option == "--short":
            full = f.call(*name.split(), "--short=false")
            r = f.call(*name.split(), "--short=true")
            return expect(f, r, lambda x: target in full["stdout"] and target not in x["stdout"] and bool(x["stdout"].strip()),
                          "Default-format tables shorten the ID only when requested.")
        r = f.call(*name.split(), *selector, "--quiet", "--short=false")
        return expect(f, r, lambda x: target in x["stdout"].splitlines() and
                      all(line.startswith(target.split(":")[0] + ":") for line in x["stdout"].splitlines()),
                      "The expected fixture ID is listed without table columns.")
    if name == "version" and option == "--json":
        return expect(f, f.call("version", "--json"), lambda r: isinstance(f.parse(r), dict) and
                      "api_revision" in r["stdout"], "Machine-readable build and revision.")
    if name == "version" and option in {"--server", "--autostart", "--timeout"}:
        missing = "unix://" + str(f.path / "missing")
        if option == "--autostart":
            r = f.call("ls", "--server", missing, "--autostart=false")
            return ("pass", "The explicit missing endpoint did not autostart.") if r["exit"] == 4 and not (f.path / "missing").exists() else ("fail", "Unexpected result for missing private endpoint.")
        if option == "--server":
            return expect(f, f.call("ls", "--server", f.endpoint, "--json"), lambda r: f.sid in r["stdout"], "Explicit private endpoint listed its fixture session.")
        r = f.call("ls", "--timeout", "invalid")
        return ("pass", "Invalid duration rejected before connecting.") if r["exit"] == 2 and "invalid" in r["stderr"] else ("fail", "Malformed duration was not rejected as usage error.")
    if name in {"config check", "config reload"} and option in {"", "--json"}:
        if name == "config check":
            bad = f.path / "config" / "bad.lua"
            bad.write_text("local = invalid")
            r = f.call("config", "check", str(f.config), "--json")
            invalid = f.call("config", "check", str(bad), "--json")
            return expect(f, r, lambda x: isinstance(f.parse(x), dict) and invalid["exit"] == 1, "Good file validates; malformed file returns 1.")
        original = f.parse(f.api("server.status")) or {}
        r = f.call("config", "reload", "--json")
        return expect(f, r, lambda x: (f.parse(x) or {}).get("generation", -1) > original.get("config", {}).get("generation", 0),
                      "Reload advances the server's config generation.")
    if name in {"kill", "session kill"} and not option:
        sid = (f.parse(f.call("new", "disposable", "--json", "--shell=none", "--", "/bin/cat")) or {}).get("session_id")
        if not sid:
            return "fail", "Could not create the disposable session."
        r = f.call(*name.split(), sid)
        return expect(f, r, lambda _: sid not in f.api("session.list")["stdout"] and f.sid in f.api("session.list")["stdout"],
                      "Target session disappeared; control session remains.")
    if name in {"send-key", "block send-key"} and option in {"", "--session", "--block", "--window", "--action"}:
        marker = "key-" + str(time.monotonic_ns())
        f.call("send", "-b", f.block, marker)
        selector = {"--session": ["-s", f.sid], "--block": ["-b", f.block],
                    "--window": ["-w", f.win], "--action": ["--action", "press"]}.get(option, [])
        r = f.call(*name.split(), *selector, "enter")
        time.sleep(.12)
        return expect(f, r, lambda _: f.call("capture", "-b", f.block, "--trim")["stdout"].count(marker) == 2,
                      "Enter sends the pending line to cat, which prints a second copy.")
    json_shapes = {"session ls": "sessions", "block ls": "blocks", "client ls": "clients",
                   "window ls": "windows", "server status": "rex_version", "session inspect": "session_id",
                   "block inspect": "block", "window inspect": "window_id"}
    if name in json_shapes and option == "--json":
        field = json_shapes[name]
        args = [f.sid] if name == "session inspect" else ["-s", f.sid] if name.startswith(("block", "window")) else []
        return expect(f, f.call(*name.split(), *args, option), lambda r: field in (f.parse(r) or {}), f"JSON includes {field}.")
    if name.startswith("completion ") and not flag:
        shell = name.split()[1]
        return expect(f, f.call(*name.split()), lambda r: "rex" in r["stdout"] and len(r["stdout"]) > 100, f"{shell} script generated; not sourced.")
    if name == "new" and option in {"--json", "--window", "--cwd", "--env"}:
        label = "check-" + option[2:]
        choices = {"--json": [], "--window": ["--window", "queue-tab"], "--cwd": ["--cwd", str(f.path)], "--env": ["--env", "QUEUE_CHECK=present"]}
        program = {"--cwd": ["/bin/pwd"], "--env": ["/usr/bin/printenv", "QUEUE_CHECK"]}.get(option, ["/bin/cat"])
        r = f.call("new", label, "--json", "--shell=none", "--keep-open", *choices[option], "--", *program)
        created = f.parse(r) or {}
        sid = created.get("session_id")
        if not sid:
            return expect(f, r, lambda _: False, "Created a session.")
        try:
            if option == "--window":
                return expect(f, f.api("session.view", session_id=sid), lambda x: "queue-tab" in x["stdout"], "The requested initial window label persisted.")
            if option in {"--cwd", "--env"}:
                expected = str(f.path) if option == "--cwd" else "present"
                matches = lambda x: x["exit"] == 0 and expected in x["stdout"]
                captured = wait_for_value(lambda: f.call("capture", "-s", sid), matches, f.request_timeout)
                return expect(f, captured, matches, "Captured the child output confirming the flag.")
            return expect(f, r, lambda _: sid.startswith("session:"), "JSON contains the created session ID.")
        finally:
            f.api("session.destroy", session_id=sid)
    if name in {"run", "split", "new", "session new", "window new"}:
        session = name in {"new", "session new"}
        window = name == "window new"
        if option in {"--interactive", "--keep-open", "--shell", "--env", "--cwd", "--label",
                      "--json", "--session", "--window", "--block", "--ratio", "--split", "--focus", "--wait", ""}:
            tag = "queue-" + str(time.monotonic_ns())
            args = ["--json"]
            if not session:
                args += ["-s", f.sid]
            if name in {"run", "split"} and option in {"--ratio", "--split", "--block"}:
                args += ["--split=below", "-b", f.block]
                if option == "--ratio":
                    args += ["--ratio=30"]
            if not session and name in {"run", "split"} and option == "--window":
                args += ["--split=right", "-w", f.win]
            if name in {"run", "split"}:
                args += ["--label", tag, "--focus=" + ("true" if option == "--focus" else "false")]
            else:
                args += [tag]
                if window and option == "--focus":
                    args += ["--focus=false"]
            before = (f.parse(f.api("session.view", session_id=f.sid)) or {}).get("active_window_id")
            program = ["/bin/cat"]
            shell = "/bin/zsh" if option in {"--shell", "--interactive"} else "none"
            args += ["--shell=" + shell]
            if option == "--cwd":
                args += ["--cwd", str(f.path)]
                program = ["/bin/sh", "-c", "pwd; exec /bin/cat"]
            elif option == "--env":
                args += ["--env", "QUEUE_PROBE=" + tag]
                program = ["/bin/sh", "-c", 'printf "%s\\n" "$QUEUE_PROBE"; exec /bin/cat']
            elif option == "--interactive":
                (f.path / "home" / ".zshrc").write_text("export QUEUE_INTERACTIVE=fixture-interactive\n")
                args += ["--interactive"]
                program = ["/bin/sh", "-c", 'printf "%s\\n" "$QUEUE_INTERACTIVE"; exec /bin/cat']
            elif option == "--shell":
                (f.path / "home" / ".zshenv").write_text("export QUEUE_SHELL=fixture-zsh\n")
                program = ["/bin/sh", "-c", 'printf "%s\\n" "$QUEUE_SHELL"; exec /bin/cat']
            elif option == "--keep-open":
                args += ["--keep-open"]
                program = ["/usr/bin/true"]
            elif option == "--wait":
                args += ["--wait"]
                program = ["/bin/sh", "-c", "exit 7"]
            elif option == "--window" and session:
                args += ["--window", tag]
            r = f.call(*name.split(), *args, "--", *program)
            if option == "--wait":
                return ("pass", "Child exit 7 propagated after terminal creation.") if r["exit"] == 7 and r["stdout"].strip() else ("fail", "Missing creation result or child exit status.")
            created = f.parse(r) or {}
            sid = created.get("session_id", f.sid)
            ids = created.get("block_ids", [])
            if not ids and created.get("initial_windows"):
                ids = created["initial_windows"][0].get("block_ids", [])
            bid = next(iter(ids), None)
            try:
                def created_effect(_):
                    if not bid:
                        return False
                    view = f.parse(f.api("session.view", session_id=sid)) or {}
                    target = next((w for w in view.get("windows", []) if bid in json.dumps(w)), {})
                    if not target:
                        return False
                    marker = {"--env": tag, "--cwd": str(f.path.resolve()), "--shell": "fixture-zsh",
                              "--interactive": "fixture-interactive"}.get(option)
                    if marker:
                        for _ in range(5):
                            if marker in f.call("capture", "-s", sid, "-b", bid)["stdout"]:
                                return True
                            time.sleep(.05)
                        return False
                    if option in {"--split", "--ratio", "--block", "--window"}:
                        if session:
                            return target.get("label") == tag
                        leaf = next((layer["layout"] for layer in target["layers"]
                                     if bid in json.dumps(layer.get("layout", {})) and f.block in json.dumps(layer.get("layout", {}))), {})
                        if option in {"--block", "--window"}:
                            return bool(leaf) and target["window_id"] == f.win
                        def rect(node, block):
                            if isinstance(node, dict):
                                if node.get("block_id") == block:
                                    return node.get("rect")
                                return next((r for child in node.values() if (r := rect(child, block))), None)
                            if isinstance(node, list):
                                return next((r for child in node if (r := rect(child, block))), None)
                            return None
                        old, new = rect(leaf, f.block), rect(leaf, bid)
                        return bool(old and new and new[1] > old[1] and
                                    (option != "--ratio" or abs(new[3] / (new[3] + old[3]) - .30) < .02))
                    if option == "--focus":
                        return view.get("active_window_id") == before if window else (
                            view.get("active_window_id") == target["window_id"] and target.get("focused_block_id") == bid)
                    if option == "--keep-open":
                        time.sleep(.1)
                        return bid in f.api("session.list_blocks", session_id=sid)["stdout"]
                    return (tag in json.dumps(target) if option == "--label" else True)
                return expect(f, r, created_effect, f"Created the named fixture terminal and verified {option or 'default creation'} by readback.")
            finally:
                for key in (".zshenv", ".zshrc"):
                    (f.path / "home" / key).unlink(missing_ok=True)
                if sid != f.sid:
                    f.api("session.destroy", session_id=sid)
                elif bid:
                    f.api("block.close", session_id=sid, block_id=bid)
    if name in {"session rename", "window rename", "block rename"} and not flag:
        kinds = {"session": (f.sid, "session.list"), "window": (f.win, "session.view"), "block": (f.block, "session.list_blocks")}
        target, getter = kinds[name.split()[0]]
        r = f.call(*name.split(), target, "queue-renamed")
        return expect(f, r, lambda _: "queue-renamed" in f.api(getter, **({} if getter == "session.list" else {"session_id": f.sid}))["stdout"], "Read back the mutated label.")
    if name in {"cp", "whoami", "block types", "actions", "keymap", "terminfo show", "skill show"}:
        if name == "cp" and option in {"", "--recursive"}:
            source, destination = f.path / "queue-copy-source", f.path / "queue-copy-destination"
            source.mkdir(exist_ok=True)
            destination.mkdir(exist_ok=True)
            tag = "queue-" + str(time.monotonic_ns())
            original = source / tag
            original.write_bytes(b"private Rex copy\n")
            target = source if option else original
            r = f.call("cp", *(["--recursive"] if option else []), ":" + str(target), str(destination))
            copied = destination / (source.name if option else "") / tag
            return expect(f, r, lambda _: copied.is_file() and copied.read_bytes() == original.read_bytes(),
                          "The private download reproduced the exact fixture bytes.")
        if name != "cp" and option in {"", "--json"}:
            queries = {"whoami": ("principal",), "block types": ("terminal",),
                       "actions": ("actions",), "keymap": ("bindings",), "terminfo show": ("rex",),
                       "skill show": ("rex",)}
            r = f.call(*name.split(), *([option] if option else []))
            return expect(f, r, lambda x: any(word in x["stdout"].lower() for word in queries[name]),
                          "Output includes the expected feature data for the private fixture.")
    if name == "do":
        marker = "queue-do-" + str(time.monotonic_ns())
        if option in {"--all", "--for"}:
            args = ["do", "-s", f.sid, "--for", ".2s", "-e", 'rex.on("window_created",function() end)']
            if option == "--all":
                args.insert(1, "--all")
                args[2:4] = []
            start = time.monotonic()
            r = f.call(*args)
            return expect(f, r, lambda x: .1 <= time.monotonic() - start < 2 and
                          "listening" in x["stderr"] and (option != "--all" or "every session" in x["stderr"].lower()),
                          "Event listener reports its scope and stops at the requested deadline.")
        if option in {"--args", "--session", "--block", "--origin", "--eval", "--action", "--json"}:
            args = ["do", "-s", f.sid, "-b", f.block]
            code = f'print("{marker}")'
            if option == "--args":
                args += ["--args", json.dumps({"marker": marker})]
                code = "print(rex.args.marker)"
            elif option in {"--session", "--block"}:
                code = "print(rex.session_id)" if option == "--session" else "print(rex.block_id)"
                marker = f.sid if option == "--session" else f.block
            elif option in {"--origin", "--action", "--json"}:
                args += ["--action", "queue_do"]
                if option == "--origin":
                    args += ["--origin", "palette"]
                if option == "--json":
                    args += ["--json"]
                code = ('rex.action{name="queue_do",title="Queue Do",run=function(ctx) '
                        + ('assert(ctx.origin=="palette"); ' if option == "--origin" else "")
                        + f'return {{marker="{marker}"}} end}}')
            if option in {"--origin", "--action", "--json"}:
                script = f.path / "config" / "queue-action.lua"
                script.write_text(code)
                r = f.call(*args, str(script))
            else:
                r = f.call(*args, "-e", code)
            return expect(f, r, lambda x: marker in x["stdout"] and
                          (option != "--json" or (f.parse(x) or {}).get("marker") == marker),
                          "The script reports the exact fixture value for the requested option.")
    if name == "wait" and option in {"", "--session", "--window", "--for", "--json"}:
        if option == "--for":
            r = f.call("wait", "--for", "120ms", f.block)
            return ("pass", "Wait reports a deadline while the terminal is still alive.") if (
                r["exit"] != 0 and re.search(r"timed?\s*out|deadline", r["stderr"], re.I) and
                f.block in f.api("session.list_blocks", session_id=f.sid)["stdout"]
            ) else ("fail", "Expected the wait deadline without closing the terminal.")
        create = f.call("run", "-s", f.sid, "--json", "--shell=none", "--keep-open", "--",
                        "/bin/sh", "-c", "sleep .4; exit 7")
        created = f.parse(create) or {}
        bid = next(iter(created.get("block_ids", [])), None)
        if not bid:
            return "fail", "Could not create the private wait target."
        args = {"--session": ["-s", f.sid], "--window": ["-s", f.sid, "-w", created["window_id"]],
                "--json": ["--json"]}.get(option, [])
        r = f.call("wait", *args, bid)
        parsed = {}
        if option == "--json":
            try:
                parsed = json.loads(r["stdout"])
            except ValueError:
                pass
        f.api("block.close", session_id=f.sid, block_id=bid)
        return ("pass", "Wait returned child exit status 7 and the requested payload.") if (
            r["exit"] == 7 and (option != "--json" or isinstance(parsed, dict) and parsed.get("exit_code") == 7)
        ) else ("fail", "Expected child exit status 7 and the requested payload.")
    if name in {"window close", "window focus", "block close", "block focus", "focus", "zoom", "block zoom"}:
        allowed = {"", "--session", "--window", "--block", "--on", "--off", "--wrap"}
        if option in allowed:
            target_window = name.startswith("window")
            moving_focus = name.endswith("focus") or name == "focus"
            block_method = not target_window
            make = ("window", "new") if target_window else ("split",)
            r = f.call(*make, "-s", f.sid, "--json", "--shell=none", "--focus=false", "--", "/bin/cat")
            created = f.parse(r) or {}
            window_id = created.get("window_id", f.win if not target_window else None)
            bid = next(iter(created.get("block_ids", [])), None)
            if not window_id or not bid:
                return "fail", "Could not create the private layout target."
            try:
                args = [*(["-s", f.sid] if option != "" else []),
                        *(["-w", window_id] if option == "--window" else [])]
                target = bid if block_method else window_id
                if option == "--wrap":
                    if target_window:
                        f.call("window", "focus", "-s", f.sid, window_id)
                    else:
                        f.call("block", "focus", "-s", f.sid, bid)
                    args += ["--wrap"]
                    target = "next" if target_window else "right"
                if name.endswith("zoom"):
                    if option == "--off":
                        f.call(*name.split(), "-s", f.sid, "--on", bid)
                    if option in {"--on", "--off"}:
                        args += [option]
                    if option == "--block":
                        args += ["-b", bid]
                        target = None
                r = f.call(*name.split(), *args, *([target] if target else []))
                def changed(_):
                    v = f.parse(f.api("session.view", session_id=f.sid)) or {}
                    w = next((x for x in v.get("windows", []) if x["window_id"] == window_id), {})
                    if name.endswith("close"):
                        return not w if target_window else bid not in json.dumps(w)
                    if moving_focus:
                        if target_window:
                            return v.get("active_window_id") == (f.win if option == "--wrap" else window_id)
                        return w.get("focused_block_id") == (f.block if option == "--wrap" else bid)
                    def zoomed(obj):
                        if isinstance(obj, dict):
                            return any(("zoom" in k and val == bid) or zoomed(val) for k, val in obj.items())
                        return isinstance(obj, list) and any(zoomed(x) for x in obj)
                    return bool(w) and zoomed(w) == (option != "--off")
                return expect(f, r, changed, f"Private session view confirms {name} selected or changed the intended target.")
            finally:
                if target_window:
                    f.api("session.close_window", session_id=f.sid, window_id=window_id)
                else:
                    f.api("block.close", session_id=f.sid, block_id=bid)
    return "untested", "No safe, outcome-asserting fixture for this variant."


def listener_fixture(f, name, option):
    with tempfile.TemporaryDirectory(prefix="q", dir=f.path.parent) as path:
        child = Fixture(f.binary, Path(path), f.trace.with_name("listener-private.log"))
        origin = "http://queue.example.invalid"
        def probe():
            if option == "--allow-anonymous":
                endpoint = child.endpoint
                try:
                    child.endpoint = f"http://127.0.0.1:{port}"
                    answer = child.parse(child.api("server.status")) or {}
                    return bool(answer.get("api_revision"))
                finally:
                    child.endpoint = endpoint
            observed = []
            for value in (origin, "http://unmatched.example.invalid"):
                try:
                    with control.Control().connect(child, origin=value):
                        observed.append(101)
                except ValueError as e:
                    match = re.match(rb"HTTP/1\.1 (\d+)", e.args[0]) if isinstance(e.args[0], bytes) else None
                    observed.append(int(match[1]) if match else 0)
                child.calls.append(dict(args=["control-upgrade", value], exit=observed[-1], stdout="", stderr=""))
            return observed == [101, 403]
        if option == "--allow-anonymous":
            with socket.socket() as reservation:
                reservation.bind(("127.0.0.1", 0))
                port = reservation.getsockname()[1]
            flags = ["--extra-listen", f"http://127.0.0.1:{port}", option]
        else:
            flags = [option, origin]
        try:
            if name == "server run":
                with child.server(*flags, setup=False):
                    valid = probe()
            else:
                started = child.call("server", "start", "--state-dir", str(child.path / "state"),
                                     "--config", str(child.config), "--restore=false", *flags)
                valid = started["exit"] == 0 and probe()
            detail = ("The unauthenticated loopback TCP caller receives server.status with an API revision." if option == "--allow-anonymous"
                      else "The configured Origin upgrades the private control socket; a different Origin is rejected.")
            return ("pass" if valid else "fail"), detail
        except (OSError, ValueError, RuntimeError) as e:
            child.calls.append(dict(args=[name, *flags], exit=None, stdout="", stderr=str(e)))
            return "fail", "Private listener did not return the expected admission result."
        finally:
            if name == "server start" and child.sock.is_socket():
                child.call("server", "stop")
            f.calls.extend(child.calls)


def foreground_fixture(f, option):
    with tempfile.TemporaryDirectory(prefix="q", dir=f.path.parent) as path:
        child = Fixture(f.binary, Path(path), f.trace.with_name("server-run" + option + ".log"))
        flags = {"--exit-empty": [option], "--restore": ["--restore=true"],
                 "--log-format": [option, "json"], "--log-level": [option, "debug"],
                 "--log-max-size": [option, "1KiB"]}[option]
        try:
            with child.server(*flags) as proc:
                if option == "--exit-empty":
                    destroyed = child.api("session.destroy", session_id=child.sid)
                    try:
                        proc.wait(timeout=15)
                    except subprocess.TimeoutExpired:
                        pass
                    valid = destroyed["exit"] == 0 and proc.returncode == 0 and not child.sock.exists()
                    child.calls.append(dict(args=["server", "run", *flags], exit=proc.returncode,
                                            stdout="", stderr=child.trace.read_text()))
                else:
                    if option == "--log-max-size":
                        for _ in range(8):
                            child.api("server.status")
                    r = child.call("server", "stop")
                    valid = r["exit"] == 0
            if option == "--restore":
                original = child.sid
                with child.server(*flags, setup=False):
                    sessions = (child.parse(child.api("session.list")) or {}).get("sessions", [])
                    valid = valid and any(item["session_id"] == original for item in sessions)
            elif option == "--log-format":
                lines = child.trace.read_text().splitlines()
                try:
                    valid = valid and bool(lines) and all(isinstance(json.loads(line), dict) for line in lines)
                except ValueError:
                    valid = False
            elif option == "--log-level":
                valid = valid and re.search(r"\bdebug\b", child.trace.read_text(), re.I) is not None
            elif option == "--log-max-size":
                log = child.trace.read_text()
                valid = (valid and child.trace.stat().st_size <= 1024
                         and f"{child.server_brand} server ready" not in log and "netapi_method=server.status" in log)
            if option == "--log-max-size":
                child.calls.append(dict(args=["server", "run", *flags], exit=proc.returncode, stdout=log, stderr=""))
                return ("differs-from-docs" if valid else "fail"), "Stable capped redirected foreground stderr; the current reference says the limit applies to detached logs only."
            if option == "--exit-empty":
                return ("pass" if valid else "fail"), "After destroying the last session and disconnecting, the private server exits cleanly and removes its socket within 15 seconds."
            return ("pass" if valid else "fail"), f"Private foreground server assertion for {option}."
        finally:
            f.calls.extend(child.calls)


def detached_fixture(f, name, option):
    with tempfile.TemporaryDirectory(prefix="q", dir=f.path.parent) as path:
        child = Fixture(f.binary, Path(path), f.trace)
        state = child.path / "state"
        extra = child.path / "extra"
        opts = {
            "--extra-listen": [option, "unix://" + str(extra)], "--socket-mode": [option, "0660"],
            "--env": [option, "REX_QUEUE_DETACHED=marker"], "--log-format": [option, "json"],
            "--log-level": [option, "debug"], "--log-max-size": [option, "8KiB"],
            **{key: [key, "1"] for key in ("--max-sessions", "--max-blocks", "--max-windows", "--max-panes")},
        }
        if option == "--config":
            child.config.write_text('rex.bind("ctrl+shift+q","pane.split")\n')
        def start(restore, flags=()):
            return child.call("server", "start", "--state-dir", str(state), "--config", str(child.config),
                              "--restore=" + str(restore).lower(), "--json", *flags)
        def ls():
            return (child.parse(child.api("session.list")) or {}).get("sessions", [])
        saves = (name == "server start" and option == "--restore") or name == "server stop"
        try:
            began = start(saves, opts.get(option, ()))
            if began["exit"] != 0 or not child.sock.is_socket():
                return expect(child, began, lambda _: False, "Starts only the disposable endpoint.")
            if name == "server start" and option == "--extra-listen":
                original = child.endpoint
                try:
                    child.endpoint = "unix://" + str(extra)
                    valid = extra.is_socket() and child.api("session.list")["exit"] == 0
                finally:
                    child.endpoint = original
            elif name == "server start" and option == "--socket-mode":
                valid = child.sock.stat().st_mode & 0o777 == 0o660
            elif name == "server start" and option == "--state-dir":
                valid = any(state.iterdir())
            elif name == "server start" and option == "--config":
                valid = "ctrl+shift+q" in child.call("keymap", "--json")["stdout"].lower()
            elif name == "server start" and option.startswith("--max-"):
                child.setup()
                if option == "--max-sessions":
                    args = ("new", "queue-rejected")
                elif option == "--max-panes":
                    args = ("split", "-s", child.sid)
                else:
                    args = ("run", "-s", child.sid)
                reject = child.call(*args, "--json", "--shell=none", "--", "/bin/cat")
                valid = reject["exit"] == 1 and re.search(r"maximum|limit", reject["stderr"], re.I) is not None
            elif name == "server start" and option == "--env":
                child.setup()
                pid = (child.parse(began) or {}).get("pid")
                result = subprocess.run(["/bin/ps", "eww", "-p", str(pid), "-o", "command="], cwd=child.path,
                                        env=child.env, capture_output=True, text=True, timeout=3)
                found = re.search(r"(?:^|\s)REX_QUEUE_DETACHED=marker(?:\s|$)", result.stdout) is not None
                child.calls.append(dict(args=["ps", "eww", "-p", str(pid)], exit=result.returncode,
                                        stdout="REX_QUEUE_DETACHED=marker" if found else "", stderr=result.stderr))
                valid = result.returncode == 0 and found
            elif saves:
                child.setup()
                stop = child.call("server", "stop", "--state-dir", str(state),
                                  *(["--discard"] if name == "server stop" else []))
                restarted = start(True)
                sessions = ls()
                valid = stop["exit"] == 0 and restarted["exit"] == 0 and (
                    not sessions if name == "server stop" else any(s["session_id"] == child.sid for s in sessions))
            elif name == "server logs" or (name == "server start" and option.startswith("--log-")):
                if option == "--follow":
                    args = ["server", "logs", "--follow", "--lines", "1", "--state-dir", str(state)]
                    proc = subprocess.Popen(child.argv(*args), cwd=child.path, env=child.env,
                                            stdout=subprocess.PIPE, stderr=subprocess.PIPE)
                    captured = bytearray()
                    try:
                        initial = wait_for_log_record(proc.stdout, captured, 0, bool, timeout=child.request_timeout)
                        request = child.api("server.version")
                        completion = initial is not None and wait_for_log_record(
                            proc.stdout, captured, initial,
                            lambda line: b"netapi_method=server.version" in line,
                            timeout=child.request_timeout,
                        ) is not None
                    finally:
                        if proc.poll() is None:
                            proc.terminate()
                        out, err = proc.communicate(timeout=3)
                    child.calls.append(dict(args=args, exit=proc.returncode,
                                            stdout=(captured + out).decode(errors="replace"),
                                            stderr=err.decode(errors="replace")))
                    valid = completion and request["exit"] == 0
                    return ("pass" if valid else "fail"), "Following emits a new private API log record after the initial line."
                if option == "--log-max-size":
                    initial = child.call("server", "logs", "--state-dir", str(state), "--all")
                    for _ in range(32):
                        child.api("server.status")
                args = ["--state-dir", str(state)] + (["--lines", "1"] if option == "--lines" else ["--all"])
                log = child.call("server", "logs", *args)
                body = log["stdout"].splitlines()
                valid = log["exit"] == 0 and bool(body)
                if option == "--lines":
                    valid = valid and len(body) == 1
                elif option == "--log-format":
                    try:
                        valid = valid and all(isinstance(json.loads(line), dict) for line in body)
                    except ValueError:
                        valid = False
                elif option == "--log-level":
                    valid = valid and any(re.search(r"\bdebug\b", line, re.I) for line in body)
                elif option == "--log-max-size":
                    ready = f"{child.server_brand} server ready"
                    valid = (valid and ready in initial["stdout"] and ready not in log["stdout"]
                             and "netapi_method=server.status" in log["stdout"] and len(log["stdout"].encode()) <= 8192)
            else:
                valid = isinstance(child.parse(began), dict) and child.api("session.list")["exit"] == 0
            return expect(child, began, lambda _: valid, "Read back the detached fixture's selected behavior.")
        finally:
            if child.sock.is_socket():
                child.call("server", "stop", "--state-dir", str(state))
            f.calls.extend(child.calls)


def hosts_fixture(f, name, option):
    with tempfile.TemporaryDirectory(prefix="q", dir=f.path.parent) as path:
        child = Fixture(f.binary, Path(path), f.trace.with_name("hosts-private.log"))
        child.env["REX_RUNTIME_DIR"] = path
        child.env["REX_AUTOSTART"] = "0"
        child.sock = child.path / "server.sock"
        child.endpoint = "unix://" + str(child.sock)
        label, endpoint = "queue-host", child.endpoint
        def read():
            return (child.parse(child.api("hosts.list")) or {}).get("hosts") or []
        try:
            with child.server(setup=False):
                if name not in {"hosts add", "hosts check missing sockets", "hosts socket endpoints"}:
                    args = {"host": {"label": label, "endpoints": [endpoint], "icon": "server"}}
                    seeded = child.api("hosts.put", **args)
                    if seeded["exit"] != 0:
                        return "fail", "Could not seed the explicit private host store."
                if name in {"hosts", "hosts list"}:
                    r = child.call(*name.split(), *([option] if option else []))
                    return expect(child, r, lambda x: label in x["stdout"] and endpoint in x["stdout"]
                                  and (not option or child.parse(x) is not None), "Lists the exact disposable host in the requested format.")
                if name == "hosts add":
                    args = ["hosts", "add", label, endpoint]
                    if option:
                        args.extend([option, "server"])
                    r = child.call(*args)
                    return expect(child, r, lambda _: any(h.get("label") == label and endpoint in h.get("endpoints", [])
                                  and (not option or h.get("icon") == "server") for h in read()), "The private home store contains the added endpoint and selected icon.")
                if name == "hosts edit":
                    if not option:
                        r = child.call("hosts", "edit", label)
                        valid = r["exit"] != 0 and len(read()) == 1 and read()[0].get("label") == label
                        return ("pass" if valid else "fail"), "Edit without a change is rejected and the record remains intact."
                    replacement = {"--label": "queue-renamed", "--endpoint": str(child.path / "missing"),
                                   "--icon": "terminal"}[option]
                    r = child.call("hosts", "edit", label, option, replacement)
                    field = {"--label": "label", "--endpoint": "endpoints", "--icon": "icon"}[option]
                    return expect(child, r, lambda _: any(replacement in h.get(field, "") for h in read()),
                                  "The exact requested edit is visible in the isolated host store.")
                if name == "hosts remove":
                    r = child.call("hosts", "remove", label)
                    return expect(child, r, lambda _: not read(), "The sole private host record is removed.")
                if name == "hosts check missing sockets":
                    stale = child.path / "stale"
                    with socket.socket(socket.AF_UNIX) as listener:
                        listener.bind(str(stale))
                    valid = True
                    for label, sock in (("queue-absent", child.path / "absent"), ("queue-stale", stale)):
                        added = child.call("hosts", "add", label, str(sock))
                        checked = child.call("hosts", "check", label)
                        valid &= added["exit"] == checked["exit"] == 0 and any(
                            label in line and "not reachable from here" in line.lower()
                            for line in checked["stdout"].splitlines())
                    return ("pass" if valid else "fail"), "Hosts check reports both nonexistent and unbound private Unix socket paths as not reachable from here."
                if name == "hosts socket endpoints":
                    added = child.call("hosts", "add", label, str(child.sock))
                    missing = child.path / "absent"
                    edited = child.call("hosts", "edit", label, "--endpoint", str(missing),
                                        "--endpoint", endpoint)
                    checked = child.call("hosts", "check", "--json", label)
                    record = next((host for host in read() if host.get("label") == label), {})
                    config = child.path / "config/host-socket.lua"
                    config.write_text(f'rex.host{{label="queue-config", endpoints={{"{missing}", "{endpoint}"}}}}\n')
                    configured = child.call("config", "check", str(config), "--json")
                    valid = (all(r["exit"] == 0 for r in (added, edited, checked, configured))
                             and record.get("endpoints") == [str(missing), endpoint]
                             and label in checked["stdout"] and endpoint in checked["stdout"]
                             and re.search(r'"status"\s*:\s*"reachable"', checked["stdout"]) is not None)
                    return ("pass" if valid else "fail"), "Private hosts add, edit and config check accept socket paths; hosts check reaches the second endpoint after the first is absent. No SSH transport is used."
                r = child.call("hosts", "check", label, *([option] if option else []))
                return expect(child, r, lambda x: label in x["stdout"] and (not option or child.parse(x) is not None)
                              and re.search(r"\b(ok|reachable|up)\b", x["stdout"], re.I) is not None,
                              "The host check reports the private Unix endpoint reachable.")
        finally:
            f.calls.extend(child.calls)


def agent_fixture(f, option):
    source = f.path / "queue-agent"
    args = ["forward", "ssh-agent"]
    if option == "--agent":
        args.extend([option, str(source)])
    elif option == "--session":
        args.extend([option, f.sid])
    agent = subprocess.Popen(["/usr/bin/ssh-agent", "-D", "-a", str(source)], cwd=f.path, env=f.env,
                             stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL)
    forward = None
    try:
        def ready(path, process):
            deadline = time.monotonic() + f.request_timeout
            while process.poll() is None and not path.is_socket() and time.monotonic() < deadline:
                time.sleep(.025)
            return path.is_socket()
        if not ready(source, agent):
            return "untested", "Could not launch the isolated empty SSH agent."
        # Query inside a newly created terminal, so the terminal, not Rex's server process, provides SSH_AUTH_SOCK.
        def query():
            label = f"agent-{time.monotonic_ns()}"
            launched = f.call("run", "-s", f.sid, "--json", "--shell=none", "--keep-open",
                              "--", "/bin/sh", "-c", "/usr/bin/ssh-add -l 2>&1; echo " + label)
            block = next(iter((f.parse(launched) or {}).get("block_ids", [])), None)
            if block is None:
                return ""
            try:
                stop = time.monotonic() + f.request_timeout
                while time.monotonic() < stop:
                    captured = f.call("capture", "-b", block, "--trim")["stdout"]
                    if label in captured:
                        return captured
                    time.sleep(.025)
                return ""
            finally:
                f.api("block.close", session_id=f.sid, block_id=block)
        before = query()
        env = {**f.env, "SSH_AUTH_SOCK": str(source) if option != "--agent" else str(f.path / "unused")}
        forward = subprocess.Popen(f.argv(*args), cwd=f.path, env=env,
                                   stdout=subprocess.PIPE, stderr=subprocess.PIPE, text=True)
        deadline = time.monotonic() + f.request_timeout
        while time.monotonic() < deadline and forward.poll() is None:
            listed = f.call("forward", "ls", "-s", f.sid, "--json")
            if str(source) in listed["stdout"]:
                break
            time.sleep(.05)
        after = query()
        valid = bool(before) and "The agent has no identities." not in before and "The agent has no identities." in after
        return ("pass" if valid else "fail"), "New private terminals reach the forwarding-only empty agent, not a host agent."
    finally:
        if forward:
            if forward.poll() is None:
                forward.terminate()
            out, err = forward.communicate(timeout=3)
            f.calls.append(dict(args=args, exit=forward.returncode, stdout=out, stderr=err))
        if agent.poll() is None:
            agent.terminate()
        agent.wait(timeout=3)
        source.unlink(missing_ok=True)


def forward_http_fixture(f, name, option):
    with socket.socket() as target:
        target.bind(("127.0.0.1", 0))
        target.listen(1)
        target.settimeout(2)
        target_port = target.getsockname()[1]
        response_marker = b"rex-queue-response"
        expected_path = "/rex-queue"
        command = [*name.split(), f"http://127.0.0.1:{target_port}{expected_path}"]
        env = f.env.copy()
        browser_marker = f.path / "browser-marker"
        browser_marker.unlink(missing_ok=True)
        if name == "forward open":
            browser = f.path / "browser-fixture"
            browser.write_text('#!/bin/sh\nprintf "%s" "$1" > ' + str(browser_marker) + '\n')
            browser.chmod(0o700)
            env["BROWSER"] = str(browser) + " %s"
        host = "::1" if option == "--bind" else "127.0.0.1"
        port = 0
        if option == "--bind":
            command.extend([option, host])
        elif option == "--port":
            with socket.socket() as reserve:
                reserve.bind((host, 0))
                port = reserve.getsockname()[1]
            command.extend([option, str(port)])
        elif option == "--session":
            command.extend([option, f.sid])
        elif option == "--url-only":
            command.append(option)
        proc = subprocess.Popen(f.argv(*command), cwd=f.path, env=env,
                                stdout=subprocess.PIPE, stderr=subprocess.PIPE, text=True)
        line = ""
        try:
            if not select.select([proc.stdout], [], [], 2)[0]:
                return "fail", "Forward did not advertise its listener."
            line = proc.stdout.readline().strip()
            url = urlsplit(line)
            if url.hostname not in {host, "localhost"} or url.path != expected_path or not url.port or (port and url.port != port):
                return "fail", "Forwarded URL did not retain the path and selected bind address/port."
            with socket.create_connection((host, url.port), timeout=2) as relay:
                relay.sendall(b"GET /rex-queue HTTP/1.0\r\n\r\n")
                with target.accept()[0] as peer:
                    peer.settimeout(2)
                    request = peer.recv(4096)
                    peer.sendall(b"HTTP/1.0 200 OK\r\nContent-Length: " + str(len(response_marker)).encode() +
                                 b"\r\n\r\n" + response_marker)
                response = http.client.HTTPResponse(relay)
                response.begin()
                valid = request.startswith(b"GET /rex-queue ") and response.read() == response_marker
            if name == "forward open" and option != "--url-only":
                deadline = time.monotonic() + 1
                while not browser_marker.exists() and time.monotonic() < deadline:
                    time.sleep(.025)
                valid = valid and browser_marker.is_file() and browser_marker.read_text() == line
            elif name == "forward open":
                valid = valid and not browser_marker.exists()
            if option == "--session":
                r = f.call("forward", "ls", "-s", f.sid)
                valid = valid and str(url.port) in r["stdout"]
            return (("pass", "Relay returns exact HTTP bytes; URL, bind, and opener match the selected option.")
                    if valid else ("fail", "Forward relay, selected session, or disposable browser assertion failed."))
        except (OSError, ValueError, http.client.HTTPException):
            return "fail", "Private HTTP relay did not complete."
        finally:
            if proc.poll() is None:
                proc.terminate()
            out, err = proc.communicate(timeout=3)
            f.calls.append(dict(args=command, exit=proc.returncode, stdout=line + "\n" + out, stderr=err))


def forward_fixture(f, name, option):
    source = f.path / "forward-target"
    bound = f.path / "forward-listener"
    source.unlink(missing_ok=True)
    bound.unlink(missing_ok=True)
    remote = option in {"--remote", "--orphaned"}
    args = ["forward", "new", option if option in {"--local", "--remote"} else "-R" if remote else "-L",
            str(bound) + ":" + str(source)]
    if name != "forward new" or option == "--session":
        args.extend(["--session", f.sid])
    with socket.socket(socket.AF_UNIX) as target:
        target.bind(str(source))
        target.listen(1)
        target.settimeout(1)
        proc = subprocess.Popen(f.argv(*args), cwd=f.path, env=f.env, stdout=subprocess.PIPE,
                                stderr=subprocess.PIPE, text=True)
        try:
            deadline = time.monotonic() + 2
            while not bound.is_socket() and proc.poll() is None and time.monotonic() < deadline:
                time.sleep(.05)
            if not bound.is_socket():
                return "fail", "Private forwarding listener did not appear."
            with socket.socket(socket.AF_UNIX) as conn:
                conn.settimeout(1)
                conn.connect(str(bound))
                conn.sendall(b"rex-queue-forward")
                with target.accept()[0] as peer:
                    peer.settimeout(1)
                    assert peer.recv(64) == b"rex-queue-forward"
                    peer.sendall(b"queue-response")
                    assert conn.recv(64) == b"queue-response"
            if name == "forward new":
                return "pass", "Relayed exact marker and response through the isolated forward."
            listed = f.call("forward", "ls", "--session", f.sid, "--quiet", "--short=false")
            ids = [x for x in listed["stdout"].splitlines() if x.startswith("block:")]
            if len(ids) != 1:
                return expect(f, listed, lambda _: False, "Lists exactly one private forward.")
            bid = ids[0]
            if name == "tunnel.info":
                r = f.api("com.superlogical.tunnel.info", session_id=f.sid, block_id=bid, args={})
                return expect(f, r, lambda x: (info := f.parse(x) or {}).get("flavor") == "dial"
                              and info.get("target") == str(source) and info.get("client_address") == str(bound),
                              "Private forward reports its exact Unix target and client-side listener.")
            if name == "forward ls":
                opts = ["--session", f.sid] if option == "--session" else [option] if option else []
                r = f.call("forward", "ls", *opts)
                if option == "--quiet":
                    valid = r["stdout"].splitlines() == [bid]
                elif option == "--json":
                    valid = isinstance(f.parse(r), (dict, list)) and bid in r["stdout"]
                elif option == "--short":
                    valid = bid not in r["stdout"] and str(bound) in r["stdout"] and any(
                        len(word) >= 5 and bid.endswith(word) for word in r["stdout"].split())
                else:
                    valid = str(bound) in r["stdout"] and str(source) in r["stdout"]
                return expect(f, r, lambda _: valid, "Read back the private forward in the requested scope or format.")
            if option == "--orphaned":
                proc.kill()
                proc.wait(timeout=3)
                deadline = time.monotonic() + 75
                while time.monotonic() < deadline:
                    state = f.call("forward", "ls", "--session", f.sid)
                    if any(line.split()[:2] == ["orphaned", bid.removeprefix("block:")[-6:]]
                           for line in state["stdout"].splitlines()):
                        break
                    time.sleep(.5)
                else:
                    f.api("block.close", session_id=f.sid, block_id=bid)
                    return "fail", "The private forward did not transition to orphaned within 75 seconds of terminating its owner."
            opts = [option] if option in {"--all", "--orphaned"} else [bid]
            r = f.call("forward", "close", "--session", f.sid, *opts)
            remaining = f.call("forward", "ls", "--quiet", "--session", f.sid)
            return expect(f, r, lambda _: remaining["exit"] == 0 and not remaining["stdout"].strip()
                          and not bound.exists(), "The private listener and forward record are gone.")
        except (OSError, AssertionError):
            return "fail", "The private Unix-socket relay did not complete its byte round trip."
        finally:
            if proc.poll() is None:
                proc.terminate()
            out, err = proc.communicate(timeout=3)
            f.calls.append(dict(args=args, exit=proc.returncode, stdout=out, stderr=err))
            source.unlink(missing_ok=True)
            bound.unlink(missing_ok=True)


def terminfo_fixture(f, name, option):
    if option == "--system":
        return "platform-only", "Requires an isolated privileged OS fixture: the flag writes /etc and /usr/share."
    with tempfile.TemporaryDirectory(prefix="q", dir=f.path.parent) as path:
        child = Fixture(f.binary, Path(path), f.trace)
        home = child.path / "home"
        (home / ".ssh").mkdir()
        ssh_config = home / ".ssh" / "config"
        ssh_config.write_text("# rex queue sentinel\n")
        # OpenSSH resolves its default config via the OS account, not HOME.
        bin_dir = child.path / "bin"
        bin_dir.mkdir()
        ssh = bin_dir / "ssh"
        ssh.write_text('#!/bin/sh\nif [ "$1" = -G ] && [ "$2" = -- ]; then\n'
                       '  shift; exec /usr/bin/ssh -G -F "$HOME/.ssh/config" "$@"\n'
                       'fi\nexec /usr/bin/ssh "$@"\n')
        ssh.chmod(0o700)
        child.env["PATH"] = str(bin_dir) + ":" + child.env["PATH"]
        try:
            if name == "terminfo remove":
                setup = child.call("terminfo", "setup")
                if setup["exit"] != 0 and "Include " not in ssh_config.read_text():
                    return expect(child, setup, lambda _: False, "Installs the guard in the private HOME.")
            def files():
                return {p.relative_to(child.path): p.read_bytes() for p in child.path.rglob("*") if p.is_file()}
            before = files()
            r = child.call(*name.split(), *([option] if option else []))
            after = files()
            if option == "--dry-run":
                valid = before == after and bool(r["stdout"].strip())
            elif name == "terminfo status":
                result = child.parse(r)
                valid = isinstance(result, dict) and "xterm-" in r["stdout"] and before == after
            elif name == "terminfo host ls":
                result = child.parse(r)
                valid = (isinstance(result, dict) and result.get("hosts") in (None, []) and
                         Path(result.get("file", "")).is_relative_to(child.path) and before == after)
            else:
                compiled = any(p.name == "xterm-rex" and ".terminfo" in p.parts for p in after)
                config = ssh_config.read_text()
                valid = compiled and "# rex queue sentinel" in config and (
                    "Include " in config if name == "terminfo setup" and option != "--entry-only"
                    else "Include " not in config)
                if option == "--json":
                    valid = valid and isinstance(child.parse(r), dict)
            if valid and r["exit"] == 1 and "ssh does not send TERM=xterm-256color" in r["stderr"]:
                return "fail", "Entry and guard were written, but the native SSH configuration self-check failed in the private HOME."
            return expect(child, r, lambda _: valid, "Read back the isolated terminfo entry, SSH include, or requested report. OpenSSH default config lookup is redirected to the private account config.")
        finally:
            f.calls.extend(child.calls)


def skill_fixture(f, name, option):
    with tempfile.TemporaryDirectory(prefix="q", dir=f.path.parent) as path:
        child = Fixture(f.binary, Path(path), f.trace)
        child.env["CLAUDE_CONFIG_DIR"] = str(child.path / "home" / ".claude")
        child.env["CODEX_HOME"] = str(child.path / "home" / ".codex")
        child.env["GIT_CONFIG_NOSYSTEM"] = "1"
        if option == "--project":
            proc = subprocess.run(["/usr/bin/git", "init", "-q"], cwd=child.path, env=child.env,
                                  capture_output=True, text=True, timeout=5)
            if proc.returncode:
                return "untested", "A disposable Git repository could not be initialized."
        pick = ["--agent", "claude"]
        project = ["--project"] if option == "--project" else []
        def files():
            return {p.relative_to(child.path): p.read_bytes() for p in child.path.rglob("*")
                    if p.is_file() and ".git" not in p.parts}
        try:
            if name != "skill setup":
                installed = child.call("skill", "setup", *pick, *project)
                if installed["exit"] != 0:
                    return expect(child, installed, lambda _: False, "Installs a skill in the disposable profile.")
            before = files()
            args = ["skill", name.split()[1]]
            if option == "--agent":
                args.extend(pick)
            elif option == "--project":
                args.extend(project + (pick if name != "skill status" else []))
            elif option:
                args.append(option)
                if option == "--session-naming":
                    args.extend(pick)
            if option == "--force":
                installed = child.call("skill", "setup", *pick)
                skill = next(iter(child.path.rglob("SKILL.md")), None)
                if not skill or installed["exit"] != 0:
                    return "fail", "Could not create a skill to replace."
                skill.write_text("fixture foreign skill")
                before = files()
                args.extend(pick)
            r = child.call(*args)
            after = files()
            changed = {p: body for p, body in after.items() if before.get(p) != body}
            removed = before.keys() - after.keys()
            if option == "--dry-run":
                valid = before == after and "rex" in r["stdout"].lower()
            elif name == "skill status":
                valid = before == after and "current" in r["stdout"] and (option != "--json" or child.parse(r) is not None)
            elif name == "skill remove":
                valid = any(p.name == "SKILL.md" for p in removed) and (option != "--json" or child.parse(r) is not None)
            else:
                valid = any(p.name == "SKILL.md" and b"Rex" in body for p, body in changed.items())
                valid = valid and (option != "--json" or child.parse(r) is not None)
                if option == "--session-naming":
                    valid = valid and any(b"session" in body.lower() for p, body in changed.items()
                                          if p.name == "settings.json")
                if option == "--project":
                    valid = valid and any(p.name == "SKILL.md" and p.parts[0] != "home" for p in changed)
            return expect(child, r, lambda _: valid, "The isolated skill files and output match the selected operation.")
        finally:
            f.calls.extend(child.calls)


def stream_fixture(f, option):
    args = ["events", *(["--session", f.sid, "--json"] if option == "--session"
                         else ["--all", "--json"] if option == "--all" else [option] if option else [])]
    proc = subprocess.Popen(f.argv(*args), cwd=f.path, env=f.env, stdout=subprocess.PIPE,
                            stderr=subprocess.PIPE, text=True)
    try:
        time.sleep(.3)
        if option == "--session":
            expected = "window_created"
            r = f.api("session.new_window", session_id=f.sid, layout={"block": {
                "flavor": "com.superlogical.terminal.shell", "options": {"command": ["/bin/cat"]}}})
            created = f.parse(r) or {}
            target = created.get("window_id")
        else:
            expected = "session_created"
            r = f.call("new", "queue-event", "--json", "--shell=none", "--", "/bin/cat")
            created = f.parse(r) or {}
            target = created.get("session_id")
        time.sleep(.15)
    finally:
        if proc.poll() is None:
            proc.terminate()
        out, err = proc.communicate(timeout=3)
        f.calls.append(dict(args=args, exit=proc.returncode, stdout=out, stderr=err))
    if target:
        if option == "--session":
            f.api("session.close_window", session_id=f.sid, window_id=target)
        else:
            f.api("session.destroy", session_id=target)
    if option:
        try:
            records = [json.loads(line) for line in out.splitlines()]
        except json.JSONDecodeError:
            records = []
        events = [item.get("payload", {}).get("event", item) for item in records]
        found = any(e.get("type") == expected and target in json.dumps(e["payload"]) for e in events if target)
        found = found and (option != "--all" or any(e.get("type") == "client_joined" for e in events))
    else:
        found = bool(target and any("created" in line.lower() and
                                    (target in line or "queue-event" in line) for line in out.splitlines()))
    return expect(f, r, lambda _: found, "The selected event stream reports the exact private object creation.")


def move_fixture(f, name, option):
    window = name == "window move"
    transfer = option in {"--to", "--focus"}
    def new_session(label):
        return f.parse(f.call("new", label, "--json", "--shell=none", "--", "/bin/cat")) or {}
    def order(sid):
        if window:
            view = f.parse(f.api("session.view", session_id=sid)) or {}
            return [w["window_id"] for w in view.get("windows", [])]
        listed = f.parse(f.api("session.list")) or {}
        return [s["session_id"] for s in listed.get("sessions", [])]
    destination = None
    if window:
        created = f.parse(f.api("session.new_window", session_id=f.sid, layout={"block": {
            "flavor": "com.superlogical.terminal.shell", "options": {"command": ["/bin/cat"]}}})) or {}
        target, anchor = created.get("window_id"), f.win
        if transfer:
            destination = new_session("queue-move-target").get("session_id")
    else:
        target, anchor = new_session("queue-move-target").get("session_id"), f.sid
    if not target or (transfer and not destination):
        return "fail", "Could not create the private move fixture."
    try:
        args = [*name.split(), *(["--session", f.sid] if window else [])]
        if transfer:
            r = f.call(*args, target, "--to", destination, *(["--focus"] if option == "--focus" else []))
            def moved(_):
                view = f.parse(f.api("session.view", session_id=destination)) or {}
                return (target not in order(f.sid) and target in [w["window_id"] for w in view.get("windows", [])]
                        and (option != "--focus" or view.get("active_window_id") == target))
            return expect(f, r, moved, "The exact window moved to the destination, with focus when requested.")
        if option == "--after":
            r = f.call(*args, anchor, option, target)
        elif option == "--index":
            r = f.call(*args, target, option, "1")
        else:
            r = f.call(*args, target, "--before", anchor)
        return expect(f, r, lambda _: order(f.sid) == [target, anchor],
                      "The selected target now precedes the original in the private server's order.")
    finally:
        if window:
            f.api("session.close_window", session_id=f.sid, window_id=target)
            if destination:
                f.api("session.destroy", session_id=destination)
        else:
            f.api("session.destroy", session_id=target)


def api(f, method):
    if method in {"com.superlogical.fs.download_begin", "com.superlogical.fs.upload_begin",
                  "com.superlogical.terminal.download_begin", "com.superlogical.terminal.upload_begin"}:
        return transfer_begin_fixture(f, method)
    if method == "com.superlogical.tunnel.info":
        return forward_fixture(f, "tunnel.info", "")
    if method in {"client.inspect", "client.keymap", "client.set_label", "client.set_script", "client.key",
                  "client.action", "client.undo_close", "client.perform", "client.reply", "data.connect",
                  "session.own_block", "session.disown_block"}:
        return control_fixture(f, method)
    if method in {"session.move_window", "session.transfer_window"}:
        layout = {"block": {"flavor": "com.superlogical.terminal.shell", "options": {"command": ["/bin/cat"]}}}
        created = f.api("session.new_window", session_id=f.sid, layout=layout)
        window = (f.parse(created) or {}).get("window_id")
        if not window:
            return expect(f, created, lambda _: False, "Creates a second window.")
        destination = None
        def windows(sid):
            return [w["window_id"] for w in (f.parse(f.api("session.view", session_id=sid)) or {}).get("windows", [])]
        try:
            if method == "session.move_window":
                r = f.api(method, session_id=f.sid, window_id=window, before_window_id=f.win)
                return expect(f, r, lambda _: windows(f.sid) == [window, f.win],
                              "Moves the newly created window before the original window.")
            new = f.parse(f.call("new", "queue-transfer-target", "--json", "--shell=none", "--", "/bin/cat")) or {}
            destination = new.get("session_id")
            if not destination:
                return "fail", "Could not create the destination session."
            bid, = f.parse(created)["block_ids"]
            r = f.api(method, session_id=f.sid, window_id=window, to_session_id=destination, focus=True)
            source_ids = windows(f.sid)
            target_view = f.parse(f.api("session.view", session_id=destination)) or {}
            target = next((w for w in target_view.get("windows", []) if w["window_id"] == window), {})
            return expect(f, r, lambda _: window not in source_ids and
                          target_view.get("active_window_id") == window and bid in json.dumps(target.get("layers")),
                          "Transfers the window and exact terminal block, then focuses the window in the destination.")
        finally:
            f.api("session.close_window", session_id=f.sid, window_id=window)
            if destination:
                f.api("session.destroy", session_id=destination)
    if method == "server.stop":
        with tempfile.TemporaryDirectory(prefix="q", dir=f.path.parent) as path:
            child = Fixture(f.binary, Path(path), f.trace.with_name("server-stop-api.log"))
            with child.server(setup=False) as proc:
                r = child.api(method)
                try:
                    proc.wait(timeout=3)
                except subprocess.TimeoutExpired:
                    pass
                f.calls.extend(child.calls)
                return expect(f, r, lambda _: proc.returncode == 0 and not child.sock.exists(),
                              "API shuts down only the independent private server and removes its socket.")
    if method == "block.method":
        return expect(f, f.api(method, session_id=f.sid, block_id=f.block, method="size", args={}),
                      lambda x: (f.parse(x) or {}).get("columns", 0) > 0,
                      "Dispatches size to the exact terminal block.")
    if method in {"session.new_block", "session.detach_block", "session.move_block", "session.swap_blocks"}:
        layout = {"block": {"flavor": "com.superlogical.terminal.shell", "options": {"command": ["/bin/cat"]}}}
        def placements():
            data = f.parse(f.api("session.list_blocks", session_id=f.sid)) or {}
            return {b["block_id"]: b for b in data.get("blocks", [])}
        if method == "session.new_block":
            response = f.api(method, session_id=f.sid, flavor="com.superlogical.terminal.shell",
                             options={"command": ["/bin/cat"]}, label="queue-detached")
        else:
            response = f.api("session.new_window", session_id=f.sid, layout=layout)
        creator = f.parse(response) or {}
        block = creator.get("block_id") or next(iter(creator.get("block_ids", [])), None)
        if not block:
            return expect(f, response, lambda _: False, "Creates the distinct fixture terminal.")
        try:
            if method == "session.new_block":
                return expect(f, response, lambda _: placements().get(block, {}).get("placement") == "detached",
                              "New terminal exists and starts detached.")
            args = {"session_id": f.sid, "block_id": block}
            if method == "session.move_block":
                args.update(anchor_block_id=f.block, direction="horizontal", side="after")
            elif method == "session.swap_blocks":
                args.update(other_block_id=f.block)
            response = f.api(method, **args)
            if method == "session.detach_block":
                return expect(f, response, lambda _: placements().get(block, {}).get("placement") == "detached",
                              "The formerly attached terminal remains present but detached.")
            data = f.parse(f.api("session.view", session_id=f.sid)) or {}
            windows = {w["window_id"]: json.dumps(w["layers"]) for w in data.get("windows", [])}
            source = windows.get(creator["window_id"], "")
            destination = windows.get(f.win, "")
            ok = block in destination and block not in source
            if method == "session.swap_blocks":
                ok = ok and f.block in source and f.block not in destination
            else:
                ok = ok and f.block in destination
            return expect(f, response, lambda _: ok, "Window layout readback confirms the exact blocks moved or swapped.")
        finally:
            if method == "session.swap_blocks":
                f.api(method, session_id=f.sid, block_id=block, other_block_id=f.block)
            f.api("block.close", session_id=f.sid, block_id=block)
            if creator.get("window_id"):
                f.api("session.close_window", session_id=f.sid, window_id=creator["window_id"])
    if method in {"session.focus_direction", "session.focus_next_pane", "session.focus_previous_pane"}:
        split = f.parse(f.call("split", "-s", f.sid, "--json", "--shell=none", "--focus=false",
                               "--", "/bin/cat")) or {}
        other = next(iter(split.get("block_ids", [])), None)
        if not other:
            return "fail", "Could not create a second focusable block."
        starting, target = (other, f.block) if method.endswith("previous_pane") else (f.block, other)
        try:
            f.call("focus", "-s", f.sid, starting)
            args = {"direction": "right"} if method.endswith("direction") else {}
            r = f.api(method, session_id=f.sid, **args)
            def focused(_):
                view = f.parse(f.api("session.view", session_id=f.sid)) or {}
                return any(w["window_id"] == f.win and w.get("focused_block_id") == target for w in view.get("windows", []))
            return expect(f, r, focused, "Read back the expected focused block in the split window.")
        finally:
            f.api("block.close", session_id=f.sid, block_id=other)
    layout = {"block": {"flavor": "com.superlogical.terminal.shell", "label": "queue-api"}}
    layers = {"session.new_layer", "session.close_layer", "session.lower_layer", "session.raise_layer",
              "session.resize_layer", "session.set_layer_state", "session.float_block"}
    if method in layers:
        bounds = [.1, .2, .4, .5]
        def view():
            response = f.parse(f.api("session.view", session_id=f.sid)) or {}
            return next((w["layers"] for w in response.get("windows", []) if w["window_id"] == f.win), [])
        def new():
            return f.api("session.new_layer", session_id=f.sid, window_id=f.win, layout=layout, bounds=bounds)
        if method == "session.float_block":
            split = f.parse(f.api("session.new_split", session_id=f.sid, anchor_id=f.block,
                                   direction="horizontal", side="after", layout=layout)) or {}
            bid = next(iter(split.get("block_ids", [])), None)
            if not bid:
                return "fail", "Could not create the disposable tiled block."
            r = f.api(method, session_id=f.sid, block_id=bid, bounds=bounds)
        else:
            r = new()
        lid = (f.parse(r) or {}).get("layer_id")
        if not lid:
            return expect(f, r, lambda _: False, "Create a floating layer.")
        cleanup = [lid]
        try:
            if method in {"session.new_layer", "session.float_block"}:
                check = lambda _: any(layer["layer_id"] == lid and layer.get("bounds") == bounds and
                                       (method != "session.float_block" or bid in json.dumps(layer)) for layer in view())
            else:
                args = {"session_id": f.sid, "layer_id": lid}
                if method == "session.resize_layer":
                    args["bounds"] = [.2, .3, .5, .6]
                    check = lambda _: any(x["layer_id"] == lid and x["bounds"] == args["bounds"] for x in view())
                elif method == "session.set_layer_state":
                    args["state"] = "minimized"
                    def check(_):
                        if not any(x["layer_id"] == lid and x.get("state") == "minimized" for x in view()):
                            return False
                        restored = f.api(method, session_id=f.sid, layer_id=lid, state="normal", focus=True)
                        vv = f.parse(f.api("session.view", session_id=f.sid)) or {}
                        win = next((w for w in vv.get("windows", []) if w["window_id"] == f.win), {})
                        return restored["exit"] == 0 and any(
                            x["layer_id"] == lid and x.get("state", "normal") == "normal" and
                            any(b["block_id"] == win.get("focused_block_id") for b in x.get("blocks", []))
                            for x in win.get("layers", []))
                elif method in {"session.lower_layer", "session.raise_layer"}:
                    other = (f.parse(new()) or {}).get("layer_id")
                    if not other:
                        return "fail", "Could not add a second floating layer."
                    cleanup.append(other)
                    if method == "session.lower_layer":
                        args["layer_id"], args["relative_layer_id"] = other, lid
                    else:
                        args["relative_layer_id"] = other
                    check = lambda _: [x["layer_id"] for x in view() if x["layer_id"] in cleanup] == [other, lid]
                else:
                    check = lambda _: all(x["layer_id"] != lid for x in view())
                r = f.api(method, **args)
            return expect(f, r, check, "Private session view reflects the floating-layer change.")
        finally:
            for layer in cleanup:
                f.api("session.close_layer", session_id=f.sid, layer_id=layer)
    if method == "block.event":
        marker = "paste-" + str(time.monotonic_ns())
        r = f.api(method, session_id=f.sid, block_id=f.block, event={"type": "paste", "payload": {"text": marker}})
        time.sleep(.15)
        return expect(f, r, lambda _: marker in f.call("capture", "-s", f.sid, "-b", f.block)["stdout"],
                      "Paste event reaches the fixture terminal.")
    if method in {"session.create", "session.destroy", "session.move"}:
        created = f.api("session.create", label="queue-api", initial_windows=[{"window_label": "queue-api", "layout": layout}])
        peer = (f.parse(created) or {}).get("session_id")
        if not peer:
            return "fail", "Could not create a peer session through the API."
        if method == "session.create":
            return expect(f, created, lambda _: peer in f.api("session.list")["stdout"], "Created peer session is listed.")
        if method == "session.destroy":
            return expect(f, f.api(method, session_id=peer), lambda _: peer not in f.api("session.list")["stdout"],
                          "Destroyed peer session disappears from the list.")
        r = f.api(method, session_id=peer, before_session_id=f.sid)
        return expect(f, r, lambda _: (listed := f.api("session.list")["stdout"]).find(peer) in range(listed.find(f.sid)),
                      "The moved peer appears before the original session.")
    if method in {"session.new_window", "session.close_window", "session.focus_window", "session.focus_next_window", "session.focus_previous_window"}:
        created = f.api("session.new_window", session_id=f.sid, window_label="queue-api", layout=layout)
        window = (f.parse(created) or {}).get("window_id")
        if not window:
            return "fail", "Could not create a peer window through the API."
        if method == "session.new_window":
            return expect(f, created, lambda _: window in f.api("session.view", session_id=f.sid)["stdout"], "Created window appears in the session view.")
        if method == "session.close_window":
            return expect(f, f.api(method, session_id=f.sid, window_id=window),
                          lambda _: window not in f.api("session.view", session_id=f.sid)["stdout"], "Closed peer window disappears.")
        start, target = f.win, window
        if method.startswith("session.focus_") and method != "session.focus_window":
            windows = (f.parse(f.api("session.view", session_id=f.sid)) or {}).get("windows", [])
            ordered = [w["window_id"] for w in windows]
            if window not in ordered or len(ordered) < 2:
                return "fail", "New window missing from the ordered view."
            position = ordered.index(window)
            target = window
            start = ordered[(position + (1 if method == "session.focus_previous_window" else -1)) % len(ordered)]
        f.api("session.focus_window", session_id=f.sid, window_id=start)
        r = f.api(method, session_id=f.sid, **({"window_id": target} if method == "session.focus_window" else {"wrap": True}))
        return expect(f, r, lambda _: (f.parse(f.api("session.view", session_id=f.sid)) or {}).get("active_window_id") == target,
                      "The resulting active window is the expected peer.")
    if method in {"session.new_split", "session.focus_block", "session.zoom_block", "block.close"}:
        created = f.api("session.new_split", session_id=f.sid, anchor_id=f.block, direction="horizontal", side="after", layout=layout)
        peer = ((f.parse(created) or {}).get("block_ids") or [None])[0]
        if not peer:
            return "fail", "Could not split the fixture terminal."
        if method == "session.new_split":
            return expect(f, created, lambda _: peer in f.api("session.view", session_id=f.sid)["stdout"], "Split adds the requested block to the view.")
        if method == "block.close":
            return expect(f, f.api(method, session_id=f.sid, block_id=peer),
                          lambda _: peer not in f.api("session.list_blocks", session_id=f.sid)["stdout"], "Closed peer block disappears from the block list.")
        if method == "session.zoom_block":
            return expect(f, f.api(method, session_id=f.sid, block_id=peer, zoom=True),
                          lambda r: (f.parse(r) or {}).get("zoomed") is True, "Zoom reports true for the peer pane.")
        r = f.api(method, session_id=f.sid, block_id=peer)
        return expect(f, r, lambda _: any(w.get("focused_block_id") == peer for w in
                      (f.parse(f.api("session.view", session_id=f.sid)) or {}).get("windows", [])),
                      "The session view reports focus on the peer pane.")
    if method == "session.attach_all":
        return expect(f, f.api(method, event_scope="session"),
                      lambda r: any(s["session_id"] == f.sid for s in (f.parse(r) or {}).get("sessions", [])),
                      "The attachment snapshot lists the exact fixture session.")
    if method in {"hosts.put", "hosts.remove"}:
        label = "queue-host-" + str(time.monotonic_ns())
        put = f.api("hosts.put", host={"label": label, "endpoints": ["ssh://localhost:1"]})
        host = (f.parse(put) or {}).get("host", {})
        if not host.get("id"):
            return "fail", "Could not store the inert host record."
        if method == "hosts.put":
            return expect(f, put, lambda _: label in f.api("hosts.list")["stdout"], "The inert host record appears in the server's private store.")
        removed = f.api("hosts.remove", id=host["id"])
        again = f.api("hosts.remove", id=host["id"])
        return expect(f, removed, lambda x: (f.parse(x) or {}).get("removed") is True and
                      (f.parse(again) or {}).get("removed") is False and label not in f.api("hosts.list")["stdout"],
                      "The host record is removed once without connecting to it.")
    readonly = {"client.list": "clients", "block_creator.list": "creators", "hosts.list": "hosts",
                "server.status": "api_revision", "server.version": "rex_version", "server.whoami": "principal",
                "session.list": "sessions", "session.list_blocks": "blocks", "session.list_clients": "clients",
                "session.describe_block": "block", "session.bootstrap": "selected_session",
                "session.help": "methods", "focus_history.reverse": "reversed", "help.all": "methods"}
    if method in readonly:
        args = {"session_id": f.sid} if method.startswith("session.") and method != "session.list" else {}
        if method == "session.describe_block":
            args["block_id"] = f.block
        if method == "session.bootstrap":
            args = {"event_scope": "all"}
        field = readonly[method]
        return expect(f, f.api(method, **args), lambda r: isinstance(f.parse(r), dict) and (not field or field in f.parse(r)),
                      f"Returns JSON object{(' with ' + field) if field else ''}.")
    terminal = {"size": "columns", "pwd": "", "title": "title", "modes": "", "ports": "", "process": "",
                "program_resume_records": "", "program_status": "", "input_mode": ""}
    short = method.rsplit(".", 1)[-1]
    if method.startswith("com.superlogical.terminal.") and short in {
        "format", "write", "list_dir", "resize", "clear", "reset", "blob_read", "set_theme", "clipboard_read",
    }:
        def terminal_call(name, **args):
            return f.api("com.superlogical.terminal." + name, session_id=f.sid, block_id=f.block, args=args)
        if short == "list_dir":
            (f.path / "queued-file").write_text("fixture")
            r = terminal_call(short, path=str(f.path), files=True, prefix="queued")
            return expect(f, r, lambda x: (f.parse(x) or {}).get("status") == "ok" and
                          any(e.get("name") == "queued-file" and e.get("file") for e in f.parse(x).get("entries", [])),
                          "Directory listing includes the private fixture file.")
        if short == "resize":
            r = terminal_call(short, columns=51, rows=17)
            return expect(f, r, lambda _: (size := f.parse(terminal_call("size")) or {}).get("columns") == 51 and size.get("rows") == 17,
                          "Reading back the size returns 51 columns and 17 rows.")
        if short == "clipboard_read":
            return clipboard_fixture(f)
        if short == "set_theme":
            with control.Control().connect(f) as peer:
                peer.call("session.attach", session_id=f.sid)
                command = "/bin/sleep .3; printf '\\033[31mqueued-theme\\033[0m'; exec /bin/cat"
                window = peer.call("session.new_window", session_id=f.sid, layout={"block": {
                    "flavor": "com.superlogical.terminal.shell",
                    "options": {"command": ["/bin/sh", "-c", command]}}}) or {}
                block = next(iter(window.get("block_ids", [])), None)
                if not block:
                    return "fail", "Could not create the themed terminal."
                def call(name, **args):
                    return peer.call("com.superlogical.terminal." + name, session_id=f.sid, block_id=block, args=args)
                try:
                    changed = call(short, palette=["1=#2468ac"])
                    invalid = call(short, foreground="not-a-color")
                    content = wait_for_value(
                        lambda: (call("format", format="vt", extra_palette=True) or {}).get("content", "").lower(),
                        lambda value: "queued-theme" in value, f.request_timeout)
                    valid = changed is not None and invalid is None and "queued-theme" in content and any(
                        value in content for value in ("#2468ac", "rgb:24/68/ac", "rgb:2424/6868/acac"))
                    return ("pass" if valid else "fail"), "VT capture exports the requested palette color; invalid colors are rejected."
                finally:
                    peer.call("block.close", session_id=f.sid, block_id=block)
        marker = "queued-" + str(time.monotonic_ns())
        r = terminal_call("write", data=marker + "\n")
        time.sleep(.12)
        content = (f.parse(terminal_call("format")) or {}).get("content", "")
        if short == "write":
            return expect(f, r, lambda x: (f.parse(x) or {}).get("bytes_written") == len(marker) + 1 and marker in content,
                          "Exact bytes queued and marker visible in captured terminal output.")
        if short == "format":
            return expect(f, terminal_call("format", format="html"), lambda x: marker in content and
                          marker in (f.parse(x) or {}).get("content", "") and "<" in (f.parse(x) or {}).get("content", ""),
                          "The same fixture marker is visible in text and HTML.")
        if short == "blob_read":
            truncated = f.parse(terminal_call("format", max_bytes=12)) or {}
            blob = truncated.get("id")
            if not blob:
                return "fail", "The limited capture did not produce a blob ID."
            prefix = truncated.get("content", "")
            tail = terminal_call(short, id=blob, offset=len(prefix.encode()))
            return expect(f, tail, lambda x: (data := f.parse(x) or {}).get("eof") is True
                          and data.get("id") == blob and prefix + data.get("data", "") == content,
                          "The blob suffix reconstructs the exact unlimited capture.")
        return expect(f, terminal_call(short), lambda _: marker in content and
                      marker not in (f.parse(terminal_call("format")) or {}).get("content", marker),
                      "The previously visible fixture line is removed.")
    if method.startswith("com.superlogical.terminal.") and short in terminal:
        field = terminal[short]
        r = f.call("api", "call", "-s", f.sid, method, json.dumps({"block_id": f.block, "args": {}}))
        return expect(f, r, lambda r: isinstance(f.parse(r), dict) and (not field or field in f.parse(r)),
                      f"Returns JSON object{(' with ' + field) if field else ''} for the fixture terminal.")
    targets = {"session.set_label": ({}, "session.list"), "session.set_block_label": ({"block_id": f.block}, "session.list_blocks"),
               "session.set_window_label": ({"window_id": f.win}, "session.view")}
    if method in targets:
        args, getter = targets[method]
        label = method.rsplit(".", 1)[-1] + "-checked"
        r = f.api(method, session_id=f.sid, label=label, **args)
        if method == "session.set_label" and r["exit"] == 0:
            f.label = label
        return expect(f, r, lambda _: label in f.api(getter, **({} if getter == "session.list" else {"session_id": f.sid}))["stdout"], "Read back the exact mutated label.")
    if method == "server.config_reload":
        return expect(f, f.api(method), lambda r: isinstance((f.parse(r) or {}).get("generation"), int), "Config reload returned a generation.")
    if method in {"target.resolve", "target.complete"}:
        label = f.label
        if method == "target.resolve":
            r = f.api(method, kinds=["session"], queries=[label, "absent-queue-target"])
            def resolved(response):
                results = (f.parse(response) or {}).get("results", [])
                return len(results) == 2 and f.sid in json.dumps(results[0]) and results[1].get("status") == "not_found"
            return expect(f, r, resolved, "Label resolves to the fixture ID, while a missing label returns not_found.")
        return expect(f, f.api(method, kinds=["session"], prefix=label[:3]), lambda r: f.sid in json.dumps((f.parse(r) or {}).get("completions")),
                      "The label prefix completes to the fixture ID.")
    if method.startswith(("server.pairing.", "server.tailscale.", "server.apple.", "com.superlogical.onboarding.")):
        return "requires-client", "Requires authorized integration or native client; not invoked."
    return "untested", "No safe, outcome-asserting fixture for this method."


SCRIPTS = {
    "h.pid": 'local h=rex.exec.start({"/bin/cat"},{stdin=true}); assert(type(h.pid)=="number" and h.pid>0); h:close_stdin(); assert(h:wait(1).ok)',
    "h:write(data)": 'local h=rex.exec.start({"/bin/cat"},{stdin=true}); h:write("queue-stdin"); h:close_stdin(); local r=h:wait(1); assert(r.ok and r.stdout=="queue-stdin")',
    "h:close_stdin()": 'local h=rex.exec.start({"/bin/cat"},{stdin=true}); assert(h:running()); h:close_stdin(); assert(h:wait(1).ok)',
    "rex.servers()": 'local a=rex.servers(); assert(type(a)=="table" and next(a)==nil)',
    "rex.wait(event[, filter][, timeout])": 'local ev,err=rex.wait("session_label_changed",{label="not-set"},.03); assert(ev==nil and err=="timeout")',
    "b:method(args)": 'assert(rex.block():size{}.columns>0)',
    "b:call(name[, args])": 'assert(rex.block():call("size",{}).columns>0)',
    "b.id": 'assert(rex.block().id==rex.args.pane)',
    "b.session_id": 'assert(rex.block().session_id==rex.session_id)',
    "rex.call(method[, args])": 'assert(rex.call("session.list", {}).sessions)',
    "rex.session.<method>(args)": "assert(rex.session.view({}).windows)",
    "rex.block.call(creator, method[, args])": 'assert(rex.block.call("com.superlogical.terminal", "size", {block_id=rex.args.pane}).columns)',
    "rex.block([target[, creator]])": 'assert(rex.block(rex.args.pane):size{}.columns > 0); assert(rex.block():size{}.columns > 0)',
    "rex.json.decode(text)": 'assert(rex.json.decode(\'{"a":42}\').a == 42)',
    "rex.json.encode(value[, opts])": 'assert(string.find(rex.json.encode({queue=42}), "42", 1, true))',
    "rex.exec(argv[, opts])": 'assert(rex.exec({"/usr/bin/printf", "queue"}).stdout == "queue")',
    "rex.exec.start(argv[, opts])": 'assert(rex.exec.start({"/usr/bin/true"}):wait().ok)',
    "rex.exec.session(argv[, opts])": 'local r=assert(rex.exec.session({"/usr/bin/printf", "queue"})); assert(r.ok and r.output:find("queue"))',
    "rex.sleep(seconds)": "rex.sleep(0.02)",
    "rex.stop([code])": "rex.stop(17)",
    "rex.every(seconds, fn)": "local t=rex.every(1,function() end); assert(t:active()); t:cancel()",
    "rex.after(seconds, fn)": "local t=rex.after(1,function() end); assert(t:active()); t:cancel()",
    "t:cancel()": "local t=rex.after(1,function() end); t:cancel(); assert(not t:active())",
    "t:active()": "local t=rex.after(1,function() end); assert(t:active()); t:cancel(); assert(not t:active())",
    "h:wait([seconds])": 'assert(rex.exec.start({"/usr/bin/true"}):wait(1).ok)',
    "h:running()": 'local h=rex.exec.start({"/bin/sleep","1"}); assert(h:running()); h:kill(); h:wait()',
    "h:kill([signal])": 'local h=rex.exec.start({"/bin/sleep","1"}); h:kill("SIGTERM"); assert(not h:wait().ok)',
    "rex.args": "assert(rex.args.pane and rex.args.pane:find('block:',1,true))",
    "rex.session_id": "assert(rex.session_id and rex.session_id:find('session:',1,true))",
    "rex.block_id": "assert(rex.block_id == rex.args.pane)",
    "rex.client_id": "assert(rex.client_id == nil)",
    "rex.layout.block{ flavor, options }": 'assert(type(rex.layout.block{flavor="com.superlogical.terminal.shell",options={}})=="table")',
    "rex.layout.horizontal(ratio, a, b)": 'local b=rex.layout.block{flavor="com.superlogical.terminal.shell"}; assert(type(rex.layout.horizontal(.25,b,b))=="table")',
    "rex.layout.vertical(ratio, a, b)": 'local b=rex.layout.block{flavor="com.superlogical.terminal.shell"}; assert(type(rex.layout.vertical(.25,b,b))=="table")',
    "rex.action{ ... }": 'rex.action{name="queue_check",title="Queue check",run=function(_, args) return args.marker end,args={marker="string"}}; assert(rex.invoke("queue_check",{marker="queue-action"})=="queue-action")',
    "rex.invoke(name[, args])": 'rex.action{name="queue_check",title="Queue check",run=function(_,args) return args.n * 3 end,args={n="number"}}; assert(rex.invoke("queue_check",{n=14}) == 42)',
    "rex.server(label)": 'local ok,err=pcall(rex.server,"queue-absent"); assert(not ok and tostring(err):find("queue-absent",1,true))',
    "b:close([args])": 'local result=rex.session.new_window{layout=rex.layout.block{flavor="com.superlogical.terminal.shell"}}; local b=assert(rex.block(result.block_ids[1])); b:close{}; local list=rex.session.list_blocks{}; for _, v in ipairs(list.blocks) do assert(v.block_id ~= b.id) end',
    "b:event(ev)": 'local b=rex.block(); b:event{type="paste",payload={text="queue-handle-paste"}}; rex.sleep(.15); assert(rex.json.encode(b:format{}):find("queue-handle-paste",1,true))',
}


def lua(f, signature):
    if signature.startswith("rex.match."):
        matcher = signature.removeprefix("rex.match.").split("(")[0]
        expressions = {
            "any": ("rex.match.any", "detect=true"),
            "uuid": ('rex.match.uuid {prefix="Q-"}', "detect=true"),
            "id": ('rex.match.id {prefix="Q-"}', "detect=true"),
            "name": ('rex.match.name {prefix="Q-"}', "detect=true"),
            "under": ("rex.match.under(" + json.dumps(str(f.path)) + ")", "detect=true"),
        }
        if matcher in expressions:
            expression, rest = expressions[matcher]
            path = f.path / "config" / "matcher.lua"
            path.write_text(f'rex.set("resume.trust.queuefixture", {{command={{"/bin/cat",{expression}}},{rest}}})\n')
            r = f.call("config", "check", str(path))
            rendered = {"any": "<any argument>", "under": f"<path under {f.path}>"}.get(matcher, f"Q-<{matcher}>")
            return expect(f, r, lambda x: f"  queuefixture (matcher.lua:1)\n    command: /bin/cat {rendered}\n" in x["stdout"],
                          "The isolated config accepts this matcher in a named resume rule; runtime matching is not tested.")
    if signature == "rex.log([level, ]message)":
        result = f.call("do", "-s", f.sid, "-e", 'rex.log("queue-default-log"); rex.log("warn","queue-warn-log")')
        return expect(f, result, lambda x: all(marker in x["stdout"] + x["stderr"] for marker in
                      ("queue-default-log", "queue-warn-log")), "Both log overloads emit their fixture messages.")
    if signature == "rex.on(event, fn)":
        code = ('rex.on("window_created",function(ctx, ev) '
                'if ev.label=="queue-event" then print(tostring(ctx.origin),ev.label,ev.window_id); rex.stop(0) end end)')
        args = ["do", "-s", f.sid, "-b", f.block, "-e", code]
        proc = subprocess.Popen(f.argv(*args), cwd=f.path, env=f.env,
                                stdout=subprocess.PIPE, stderr=subprocess.PIPE, text=True)
        try:
            time.sleep(.35)
            trigger = f.api("session.new_window", session_id=f.sid, window_label="queue-event",
                            layout={"block": {"flavor": "com.superlogical.terminal.shell"}})
            out, err = proc.communicate(timeout=3)
        except subprocess.TimeoutExpired:
            proc.terminate()
            out, err = proc.communicate(timeout=3)
        finally:
            if proc.poll() is None:
                proc.kill()
                proc.wait()
        result = dict(args=args, stdout=out, stderr=err, exit=proc.returncode)
        f.calls.append(result)
        created = f.parse(trigger) or {}
        target = f'\tqueue-event\t{created.get("window_id")}'
        delivery = [line for line in out.splitlines() if line.endswith(target)]
        if proc.returncode == 0 and len(delivery) == 1 and delivery[0] != "event" + target:
            return "differs-from-docs", f"Callback received the exact window ID and label, but ctx.origin was {delivery[0].split(chr(9), 1)[0]!r} instead of 'event'."
        return expect(f, result, lambda _: delivery == ["event" + target],
                      "A separate CLI mutation invokes the Lua handler with event origin and the exact label and window ID.")
    config_scripts = {
        "rex.bind(key, action[, args])": 'rex.bind("ctrl+shift+q","pane.split",{direction="right"}); assert(rex.bindings({key="ctrl+shift+q"})[1].args.direction=="right")',
        "rex.bind(key, fn)": 'rex.bind("ctrl+shift+q",function() return true end); assert(type(rex.bindings({key="ctrl+shift+q"})[1].fn)=="function")',
        "rex.bindings([filter])": 'rex.bind("ctrl+shift+q","pane.split"); assert(#rex.bindings({key="ctrl+shift+q"})==1 and #rex.bindings({key="ctrl+shift+d"})==0)',
        "rex.mode(name[, options])": 'rex.mode("queue",{exclusive=true}); assert(rex.modes()[1].exclusive==true)',
        "rex.modes()": 'rex.mode("queue"); assert(rex.modes()[1].name=="queue" and rex.modes()[1].exclusive==false)',
        "rex.unbind(key[, target])": 'rex.bind("ctrl+shift+q","pane.split"); assert(rex.unbind("ctrl+shift+q","pane.split")==1 and #rex.bindings({key="ctrl+shift+q"})==0)',
        "rex.unbind{ mode = name }": 'rex.mode("queue"); rex.bind("queue/ctrl+shift+q","pane.split"); rex.unbind{mode="queue"}; assert(#rex.modes()==0 and #rex.bindings({mode="queue"})==0)',
        "rex.unbind(binding)": 'rex.bind("ctrl+shift+q","pane.split"); assert(rex.unbind(rex.bindings()[1])==1 and #rex.bindings()==0)',
        "rex.set(key, value)": 'rex.set("resume.trust.codex", false)',
        "rex.host{ ... }": 'rex.host{label="queue-probe", endpoint="ssh://localhost:1"}',
    }
    if signature in config_scripts:
        path = f.path / "config" / "overload.lua"
        path.write_text(config_scripts[signature] + "\n")
        r = f.call("config", "check", str(path), "--json")
        return expect(f, r, lambda x: isinstance(f.parse(x), dict), "Private config passed overload-specific checks without applying it globally.")
    code = SCRIPTS.get(signature)
    if code is None:
        return ("requires-client", "Native client not attached.") if signature.startswith(("rex.ui.", "rex.client.")) else ("untested", "No verified Lua fixture for this overload.")
    r = f.call("do", "-s", f.sid, "-b", f.block, "-e", code, "pane=" + f.block)
    if signature == "rex.stop([code])":
        return ("pass", "Exits with the requested status 17.") if r["exit"] == 17 else ("fail", "Exit was not 17.")
    if signature in {"rex.block([target[, creator]])", "rex.exec.session(argv[, opts])"} and "non-function" in r["stderr"]:
        return "differs-from-docs", "Documented callable resolved to a non-function on this build."
    if signature.startswith(("b:", "b.")) and "non-function" in r["stderr"]:
        return "differs-from-docs", "This handle member requires the callable rex.block from preview."
    return expect(f, r, lambda _: True, "The targeted Lua invocation and assertion returned exit 0.")


PREVIEW_LUA = {
    "1.0.2-preview.1/5": "assert(rex.session.list({}).sessions[1].session_id == rex.session_id)",
    "1.0.2-preview.1/7": """local b=rex.block(); b:write{data=string.rep('old-line\\r\\n',25)..'recent-marker\\r\\n'};
rex.sleep(.15); local full=b:format{}; local live=b:format{area={from={tag='active',x=0,y=0}}}
local all=rex.json.encode(full); local screen=rex.json.encode(live)
assert(all:find('old-line',1,true) and screen:find('recent-marker',1,true) and #screen < #all,screen)""",
    "1.0.2-preview.1/11": "local function f() return false end; local x=f() and 1; assert(x==false); local y=true; x=(y or f()) and x; assert(x==false)",
    "1.0.2-preview.1/12": "local t={1,2}; assert(table.remove(t,0)==nil and #t==2 and os.difftime(42)==42)",
    "1.0.2-preview.1/13": "assert(string.format('%x %X %o %u',-1,-1,-1,42)=='ffffffffffffffff FFFFFFFFFFFFFFFF 1777777777777777777777 42')",
    "1.0.2-preview.1/14": "assert(tonumber('10000000000000000',16)==18446744073709551616 and tonumber('10000000000000800',16)==18446744073709551616)",
}

STABLE_RELEASE_LUA = {
    "1.0.0/15": """local path=rex.args.path
      local f=assert(io.open(path,"w")); f:write("marker"); f:close()
      f=assert(io.open(path,nil)); assert(f:read(1)=="m")
      assert(f:seek(nil,nil)==1 and f:read("*a")=="arker"); f:close()
      assert(io.input(nil)==io.input() and io.output(nil)==io.output())""",
    "1.0.0/24": """local body=[=[
      local t={a=2,b=4,c=8}
      local total=0
      for k in next,t do total=total+t[k] end
      return total
      ]=]
      assert(assert(load(function() local chunk=body; body=nil; return chunk end))()==14)""",
    "1.0.1/2": """for _, source in ipairs({'return 10and true','return 1or 2','if 1==1then return end'}) do
      local fn,err=loadstring(source); assert(not fn and err:find('malformed number',1,true),err) end""",
    "1.0.1/3": """for _, literal in ipairs({'10a','1..2','1_000','0x'}) do
      local fn,err=loadstring('return '..literal); assert(not fn and err:find('malformed number',1,true)
      and err:find(literal,1,true),err) end""",
    "1.0.1/4": "assert(table.maxn({[1]=1,[2.5]=2,[-3]=3})==2.5)",
    "1.0.1/5": """assert(string.sub('abc',1,math.huge)=='abc'); for _, fn in ipairs({
      function() string.sub('abc',0/0) end,function() string.rep('x',0/0) end,
      function() unpack({1},0/0) end}) do local ok,err=pcall(fn); assert(not ok and
      tostring(err):find('number has no integer representation',1,true),err) end""",
    "1.0.1/7": """for _, n in ipairs({-1,256}) do local ok,err=pcall(string.char,n);
      assert(not ok and err:find('invalid value',1,true),err) end;
      local ok,err=pcall(unpack,{},1,1000000); assert(not ok and err:find('too many results to unpack',1,true),err)""",
    "1.0.1/8": """assert(('abc'):sub(-math.huge,3)=='abc')
      assert(os.difftime(2^62,-2^62)==2^63)
      local function check() assert(debug.getlocal(1,0)==nil and debug.getlocal(1,-1)==nil) end; check()""",
    "1.0.1/9": """local expected={['%d']='9223372036854775807',['%i']='9223372036854775807',
      ['%u']='9223372036854775807',['%x']='7fffffffffffffff',['%X']='7FFFFFFFFFFFFFFF',['%o']='777777777777777777777'}
      for _,fmt in ipairs({'%d','%i','%x','%X','%o','%u'}) do
      local ok,nan=pcall(string.format,fmt,0/0); local inf=string.format(fmt,math.huge)
      assert(not ok and inf==expected[fmt],fmt..' NaN: '..tostring(nan)..'; infinity: '..inf) end""",
    "1.0.1/10": """local n=2^63; assert(tostring(n)=='9.223372036854776e+18')
      assert(rex.exec({'/usr/bin/printf','%s',n}).stdout==tostring(n))
      local _,err=pcall(error,n); assert(tostring(err)==tostring(n))""",
    "1.0.1/11": "assert(tostring(-1/math.huge)=='-0')",
    "1.0.0/4": """local sum=0; for i='1','3' do sum=sum+i end
      assert(sum==6 and 0x1p4==16 and 0x1.8==1.5)
      local fn,err=loadstring('return 0x1p'); assert(not fn and err:find('malformed number',1,true),err)""",
    "1.0.0/2": r"""assert(tonumber('1e2')==100 and tonumber('-0x10')==-16 and
      tonumber('0x1.8')==1.5 and tonumber(' 10\r')==10)
      assert(tonumber('0x-10')==nil and tonumber('1_0.5')==nil)
      local ok,err=pcall(tonumber,'10',37); assert(not ok and err:find('base out of range',1,true),err)""",
    "1.0.0/3": """assert('010'+0==10 and ('hello'):sub('0x2')=='ello' and string.format('%d','010')=='10')
      for _,v in ipairs({'0b11','inf'}) do assert(tonumber(v)==nil and not pcall(function() return v+0 end)) end""",
    "1.0.0/5": """local t={'b'}; table.insert(t,'1','a'); assert(t[1]=='a' and t[2]=='b')
      assert(('hello'):sub('2')=='ello' and select('2','a','b')=='b' and string.format('%x','255')=='ff')""",
    "1.0.0/6": """local h=rex.exec.start({'/bin/sleep','20'}); assert(h:running())
      h:kill(9); local r=assert(h:wait(2)); assert(r.code==-1 and r.signal=='SIGKILL',r.signal)""",
    "1.0.0/7": """assert(math.huge>1e308 and tostring(math.huge)=='inf' and
      tostring(-math.huge)=='-inf' and tostring(0/0)=='nan')""",
    "1.0.0/8": """local infinity=math.huge
      local function rejects(fn)
        local ok,value,err=pcall(fn)
        assert(not ok or (value==nil and err~=nil))
      end
      rejects(function() return rex.json.encode({value=infinity}) end)
      rejects(function() return rex.call("session.list",{fixture=infinity}) end)
      assert(rex.exec({"/usr/bin/printf","queue-infinite-timeout"},{timeout=infinity}).stdout
        =="queue-infinite-timeout")
      print("queue-infinite-exec")
      local timer=rex.after(infinity,function() error("infinite timer fired") end)
      assert(timer:active())
      timer:cancel()
      print("queue-infinite-timer")""",
    "1.0.0/9": """local s='abc'; assert(select('#',s:byte())==1 and s:byte()==97)
      assert(select('#',s:byte(2,nil))==1 and s:byte(2,nil)==98)
      local a,b=s:byte(0,2); assert(a==97 and b==98 and select('#',s:byte(0,2))==2)""",
    "1.0.0/10": """local function check(value)
      local ok,err=pcall(string.gsub,'a','.',value)
      assert(not ok and err:find('invalid replacement value',1,true),err) end
      check({a={}}); check(function() return {} end)
      assert(('a'):gsub('.',function() return false end)=='a' and ('a'):gsub('.',12)=='12')""",
    "1.0.0/11": """assert(table.concat({'a'},'',2,1)=='')
      assert(not pcall(table.concat,{'a',nil,'c'},'',1,3))
      assert(table.concat({'a','b'},7,1,2)=='a7b')""",
    "1.0.0/14": """local co=coroutine.create(select)
      local ok,one,two=coroutine.resume(co,2,'a','b','c')
      assert(ok and one=='b' and two=='c' and coroutine.status(co)=='dead')
      local wrapped=coroutine.wrap(function() error('queue-coroutine') end)
      local success,err=pcall(wrapped); assert(not success and err:find('queue-coroutine',1,true),err)
      success,err=pcall(wrapped); assert(not success and err:find('dead',1,true),err)""",
    "1.0.0/26": """local path=rex.args.path; local w=assert(io.open(path,'w'))
      w:write('queue-one\\nqueue-two\\n'); w:close()
      local tokens=('queue-one queue-two'):gmatch('%S+')
      assert(tokens()=='queue-one' and tokens()=='queue-two' and tokens()==nil)
      local function check(read) assert(read()=='queue-one' and read()=='queue-two' and read()==nil) end
      check(io.lines(path)); local r=assert(io.open(path)); check(r:lines()); r:close()
      local ok,err=pcall(io.lines,path..'.missing')
      assert(not ok and tostring(err):find(path..'.missing',1,true),err)""",
    "1.0.0/19": """for _,stream in ipairs({io.stdout,io.stderr,io.stdin}) do
      local ok,err=stream:close(); assert(ok==nil and err:find('cannot close standard file',1,true),err) end
      print('queue-stdout-open')""",
    "1.0.0/21": """local function f()
      local n=1; local function increment() n=n+1 end
      assert(not pcall(function() increment(); error('fixture') end)); increment(); return n end
      assert(f()==3)""",
    "1.0.0/22": """local sum=0; for i=1,10 do if false then sum=-999 end; sum=sum+i end
      local n=0; while n<4 do if false then error('fixture') end; n=n+1 end
      assert(sum==55 and n==4)""",
    "1.0.0/23": """local function f() return 'value' end; local short={10,20,s=f()}
      assert(short[1]==10 and short[2]==20 and short.s=='value')
      local src="local function f() return 'value' end; return {"..string.rep('1,',64)..'f()}'
      local long=assert(loadstring(src))(); assert(#long==65 and long[65]==f())
      local function g(...) local a,b=10,20; local c=(f()); local d=(...);
        assert(a==10 and b==20 and c=='value' and d=='fixture') end
      g('fixture','other')""",
    "1.0.0/25": """local t={}; for i=1,10000 do t[i]='x' end
      assert(table.concat(t)==string.rep('x',10000)); local src=string.rep('a',100000)
      local out,n=src:gsub('a','b'); assert(out==string.rep('b',100000) and n==100000)
      for _,c in ipairs({0,-1}) do out,n=src:gsub('a','b',c); assert(out==src and n==0) end""",
    "1.0.0/27": """math.randomseed(123); local a,b=math.random(),math.random()
      math.randomseed(123); assert(math.random()==a and math.random()==b)
      for _,bounds in ipairs({{0},{5,1}}) do local ok,err=pcall(math.random,unpack(bounds))
        assert(not ok and err:find('interval is empty',1,true),err) end""",
    "1.0.0/28": """local function recur() return 1+recur() end
      local ok,err=pcall(recur); assert(not ok and tostring(err):find('stack overflow',1,true),err)""",
    "1.0.0/29": """local bad,err
      rex.action{name="queue_yield",title="Queue yield",run=function() coroutine.yield() end}
      rex.action{name="queue_next",title="Queue next",run=function() return "queue-next" end}
      local ok=pcall(function() bad,err=rex.invoke("queue_yield") end)
      assert(not ok or (bad==nil and err~=nil))
      assert(rex.invoke("queue_next")=="queue-next")
      local co=coroutine.create(function() return pcall(coroutine.yield) end)
      local resumed,protected,message=coroutine.resume(co)
      assert(resumed and not protected and tostring(message):find(
        "attempt to yield across metamethod/C-call boundary",1,true))
      assert(coroutine.status(co)=="dead")""",
    "1.0.0/30": """local n=4096
      local fn=assert(loadstring("return 1"..string.rep("+1",n)))
      assert(fn()==n+1)""",
}


def stable_release_probes(f):
    out = {}
    numeric = lua_numeric_context_probe(f)
    out["1.0.1/1"] = numeric
    out["1.0.1-preview.1/1"] = dict(
        numeric, detail="Tested on later Stable, not the named preview. " + numeric["detail"])
    for key, source in STABLE_RELEASE_LUA.items():
        f.calls = []
        args = ["--args", json.dumps({"path": str(f.path / "queue-lua-lines")})] if key in {"1.0.0/15", "1.0.0/26"} else []
        result = f.call("do", "-s", f.sid, "-b", f.block, "-e", source, *args)
        scope = {
            "1.0.1/11": "Negative-zero formatting only; throughput was not benchmarked.",
            "1.0.0/9": "Byte-range outputs only; the performance claim is not measured.",
            "1.0.0/25": "Checks exact large concat and substitution results, including zero and negative limits; timing was not benchmarked.",
            "1.0.0/27": "Seed reproducibility and invalid intervals; cross-script isolation is untested.",
            "1.0.0/29": "A yielding action errors without preventing a subsequent action; a protected coroutine yield returns the documented diagnostic.",
            "1.0.0/30": "Compiles and evaluates a 4,096-operator expression; the sub-millisecond claim was not benchmarked.",
            "1.0.0/8": "Checks infinity in JSON, raw API arguments, exec timeout, and a cancellable timer. rex.wait, rex.sleep and rex.set are not covered.",
        }.get(key, "Scoped Lua assertions on isolated macOS arm64 Stable.")
        status, detail = expect(f, result, lambda r: key != "1.0.0/8" or
                                {"queue-infinite-exec", "queue-infinite-timer"} <= set(r["stdout"].splitlines()), scope)
        if key == "1.0.1/9" and "%u NaN: nan; infinity: inf" in result["stderr"]:
            status, detail = "differs-from-docs", "Stable %u string formatting emits nan and inf instead of the advertised integer semantics."
        out[key] = dict(status=status, detail=detail, calls=f.calls)
        if key.startswith("1.0.1/"):
            earlier = key.replace("1.0.1/", "1.0.1-preview.1/")
            out[earlier] = dict(status=status, detail="Checked on the later Stable binary, not the named Preview build. " + detail, calls=f.calls)
        if key == "1.0.0/2":
            out["1.0.0-preview.3/2"] = dict(status=status, detail="Checked the numeric literals and base diagnostics on later Stable, not the named Preview build.", calls=f.calls)
    f.calls = []
    missing = f.path / "missing"
    r = subprocess.run([str(f.binary), "-S", "unix://" + str(missing), "--timeout", "2s", "ls"],
                       cwd=f.path, env={**f.env, "REX_AUTOSTART": "0"}, capture_output=True, text=True, timeout=5)
    f.calls.append(dict(args=["REX_AUTOSTART=0", "-S", "unix://" + str(missing), "ls"],
                        exit=r.returncode, stdout=r.stdout, stderr=r.stderr))
    ok = r.returncode != 0 and "autostart" in r.stderr.lower() and not missing.exists()
    probe = dict(status="pass" if ok else "fail",
                 detail="With REX_AUTOSTART=0 and no CLI override, the missing private server stays stopped and the command explains why.",
                 calls=f.calls)
    for key in ("1.0.0/240", "1.0.0/254"):
        out[key] = probe
    f.calls = []
    source, remote, downloaded = (f.path / n for n in ("release-copy-source", "release-copy-remote", "release-copy-readback"))
    contents = bytes(range(256)) * 32
    source.write_bytes(contents)
    uploaded = f.call("cp", str(source), ":" + str(remote))
    downloaded_result = f.call("cp", ":" + str(remote), str(downloaded))
    status, detail = expect(f, downloaded_result, lambda _: uploaded["exit"] == 0 and remote.is_file() and
                            downloaded.is_file() and remote.read_bytes() == downloaded.read_bytes() == contents,
                            "Copies exact binary bytes in both directions through the private server.")
    out["1.0.0/73"] = dict(status=status, detail=detail, calls=f.calls)
    f.calls = []
    cases = (
        ("session.create", {"label": "queue-idempotent"}, "session_id"),
        ("session.new_window", {"session_id": f.sid, "layout": fixture_layout()}, "window_id"),
        ("session.new_split", {"session_id": f.sid, "anchor_id": f.block, "direction": "horizontal",
                               "side": "after", "layout": fixture_layout()}, "block_ids"),
        ("session.new_layer", {"session_id": f.sid, "window_id": f.win, "bounds": [.1, .1, .4, .4],
                               "layout": fixture_layout()}, "layer_id"),
        ("session.new_block", {"session_id": f.sid, "flavor": "com.superlogical.terminal.shell",
                               "options": {"command": ["/bin/cat"]}}, "block_id"),
    )
    retries_match = True
    for method, args, key in cases:
        def add():
            return f.parse(f.api(method, **args, idempotency_key="queue-" + method)) or {}
        first, second = add(), add()
        retries_match = retries_match and bool(first.get(key)) and first[key] == second.get(key)
    out["1.0.0/65"] = dict(status="pass" if retries_match else "fail", calls=f.calls,
                           detail="Checks equal created-resource IDs after a retry on each of five creation methods.")
    f.calls = []
    help_text = f.call("wait", "--help")
    status, detail = expect(f, help_text, lambda x: bool(re.search(
        r"already closed when wait started is\s+reported as not found, with status 3", x["stdout"])),
        "The wait help expressly documents exit status 3 for an already-closed target.")
    out["1.0.0/35"] = dict(status=status, detail=detail, calls=f.calls)
    f.calls = []
    waits_match = True
    for code in (2, 130):
        command = ["/bin/sh", "-c", f"/bin/sleep .3; exit {code}"]
        for subcommand in ("run", "split"):
            r = f.call(subcommand, "-s", f.sid, "--wait", "--shell=none", "--", *command)
            waits_match &= r["exit"] == code and not re.search(r"usage:|interrupted", r["stderr"] + r["stdout"], re.I)
        launched = f.parse(f.call("run", "-s", f.sid, "--json", "--keep-open", "--shell=none", "--", *command)) or {}
        block = next(iter(launched.get("block_ids", [])), None)
        if block:
            r = f.call("wait", "-s", f.sid, block)
            waits_match &= r["exit"] == code and not re.search(r"usage:|interrupted", r["stderr"] + r["stdout"], re.I)
            f.api("block.close", session_id=f.sid, block_id=block)
        else:
            waits_match = False
    out["1.0.0/46"] = dict(status="pass" if waits_match else "fail", calls=f.calls,
                         detail="Checks child statuses 2 and 130 for run --wait, split --wait and wait, without usage or interrupted text.")
    out["1.0.0/90"] = tiled_zoom_probe(f)
    out["1.0.0/117"] = focus_history_probe(f)
    f.calls = []
    who = f.call("whoami", "--json")
    status = f.parse(f.api("server.status")) or {}
    identity = f.parse(who) or {}
    matches = (status.get("api_revision", 0) > 0 and identity.get("api_revision") == status["api_revision"]
               and "api_min_revision" in identity and "log_path" in identity)
    probe = dict(status="pass" if matches else "differs-from-docs" if identity else "fail", calls=f.calls,
                 detail="Checks that whoami JSON matches server.status's nonzero API revision and includes api_min_revision and log_path on the private foreground listener.")
    for key in ("1.0.0/208", "1.0.0/226"):
        out[key] = probe
    out.update(stable_release_lifecycle(f))
    out.update(stable_release_reports(f))
    return out


def tiled_zoom_probe(f):
    f.calls = []
    split = f.parse(f.api("session.new_split", session_id=f.sid, anchor_id=f.block,
                          direction="horizontal", side="after", layout=fixture_layout())) or {}
    split_id = next(iter(split.get("block_ids", [])), None)
    zoom = f.api("session.zoom_block", session_id=f.sid, block_id=f.block, zoom=True)
    layer = f.parse(f.api("session.new_layer", session_id=f.sid, window_id=f.win,
                         bounds=[.1, .1, .4, .4], layout=fixture_layout(), focus=True)) or {}
    layer_id = layer.get("layer_id")
    preserved = documented_label = old_label = False
    if layer_id:
        def window_view():
            view = f.parse(f.api("session.view", session_id=f.sid)) or {}
            return next((w for w in view.get("windows", []) if w["window_id"] == f.win), {})

        while_focused = window_view()
        inspected = f.call("window", "inspect", "-s", f.sid, f.win)
        closed = f.api("session.close_layer", session_id=f.sid, layer_id=layer_id)
        after_close = window_view()
        preserved = (bool(split_id) and zoom["exit"] == inspected["exit"] == closed["exit"] == 0
                     and while_focused.get("focused_block_id") in layer.get("block_ids", [])
                     and while_focused.get("tiled_zoomed_block_id") == after_close.get("tiled_zoomed_block_id") == f.block)
        fields = inspected["stdout"].splitlines()
        documented_label = f"tiled-zoomed-block: {f.block}" in fields
        old_label = f"zoomed-block: {f.block}" in fields
    f.api("session.zoom_block", session_id=f.sid, block_id=f.block, zoom=False)
    if split_id:
        f.api("block.close", session_id=f.sid, block_id=split_id)
    status = "pass" if preserved and documented_label else "differs-from-docs" if preserved and old_label else "fail"
    detail = ("Checks that the exact tiled zoom ID survives floating focus and closure and that CLI inspect reports tiled-zoomed-block."
              if status != "differs-from-docs" else
              "The tiled zoom survives floating focus and closure, but CLI inspect prints zoomed-block instead of tiled-zoomed-block.")
    return dict(status=status, detail=detail, calls=f.calls)


def focus_history_probe(f):
    f.calls = []
    valid = False
    with control.Control().connect(f) as peer:
        made = peer.call("session.create", label="queue-history",
                         initial_windows=[{"layout": fixture_layout()}]) or {}
        sid = made.get("session_id")
        if sid:
            try:
                attached = peer.call("session.attach", session_id=sid) or {}
                windows = attached.get("view", {}).get("windows", [])
                if windows:
                    win = windows[0]["window_id"]
                    blocks = [b["block_id"] for layer in windows[0]["layers"] for b in layer["blocks"]]
                    for _ in range(2):
                        split = peer.call("session.new_split", session_id=sid, anchor_id=blocks[-1],
                                          direction="horizontal", side="after", layout=fixture_layout()) or {}
                        blocks.extend(split.get("block_ids", []))
                    if len(blocks) == 3:
                        a, b, c = blocks

                        def focus(bid):
                            return peer.call("session.focus_block", session_id=sid, block_id=bid) is not None

                        def selected():
                            view = peer.call("session.view", session_id=sid) or {}
                            return next((w.get("focused_block_id") for w in view.get("windows", [])
                                         if w["window_id"] == win), None)

                        order = all(focus(bid) for bid in (b, a, c))
                        before = peer.call("focus_history.reverse", session_id=sid) or {}
                        earlier = (peer.call("focus_history.reverse", session_id=sid, cursor=before["cursor"]) or {}
                                   if "cursor" in before else {})
                        closed = (focus(a) and focus(c)
                                  and peer.call("block.close", session_id=sid, block_id=c) is not None
                                  and selected() == a)
                        detached = (focus(b) and focus(a)
                                    and peer.call("session.detach_block", session_id=sid, block_id=a) is not None
                                    and selected() == b)
                        other = peer.call("session.new_window", session_id=sid, layout=fixture_layout(), focus=True) or {}
                        other_id = other.get("window_id")
                        closed_window = (bool(other_id)
                                         and peer.call("session.close_window", session_id=sid, window_id=other_id) is not None
                                         and (peer.call("session.view", session_id=sid) or {}).get("active_window_id") == win)
                        valid = (order and before.get("reversed") is True and before.get("block_id") == a
                                 and earlier.get("reversed") is True and earlier.get("block_id") == b
                                 and closed and detached and closed_window)
            finally:
                peer.call("session.destroy", session_id=sid)
    return dict(status="pass" if valid else "fail", calls=f.calls,
                detail="Checks two exact cursor-linked focus-history steps and focus restoration after pane close, detach, and window close in a private session.")


def lua_numeric_context_probe(f):
    f.calls = []
    source = """assert(tonumber('9007199254740993') == 2^53)
assert(tostring(2^63) == '9.223372036854776e+18')
assert(('abc'):sub(-math.huge, math.huge) == 'abc')
local nan = 0/0
assert(nan ~= nan and tostring(nan) == 'nan')
local ok, err = pcall(string.sub, 'abc', nan)
assert(not ok and tostring(err):find('number has no integer representation', 1, true))
"""
    script = f.path / "config/queue-numeric.lua"
    script.write_text(source)
    checked = f.call("config", "check", str(script), "--json")
    scripted = f.call("do", "-s", f.sid, "-e", source + "print('queue-numeric-ok')")
    valid = checked["exit"] == scripted["exit"] == 0 and scripted["stdout"].strip() == "queue-numeric-ok"
    return dict(status="pass" if valid else "fail", calls=f.calls,
                detail="Runs equivalent large-number, infinity and NaN assertions in the init.lua "
                       "checker and rex do on macOS arm64. Intel agreement and other Lua semantics "
                       "were not checked.")


def stable_release_reports(f):
    out = {}
    out["1.0.0/278"] = interrupted_status_probe(f)
    out["1.0.0/112"] = concurrent_terminal_probe(f)
    out["1.0.0/152"] = forward_block_probe(f)
    out["1.0.0/110"] = inaccessible_cwd_probe(f)
    out["1.0.0/137"] = close_nohup_probe(f)
    out["1.0.0/89"] = idle_http_probe(f)
    out["1.0.0/62"] = resume_config_probe(f)
    out["1.0.0/147"] = client_disconnect_probe(f)
    out["mac-0.1.0-preview.7/40"] = lost_client_probe(f)
    out["mac-0.1.0-preview.10/2"] = lua_layout_action_probe(f)
    suspended = lua_suspended_handler_probe(f)
    if suspended["status"] != "untested":
        out["mac-0.1.0-preview.10/24"] = suspended
    out["1.0.0/81"] = shell_command_name_probe(f)
    out["1.0.0/220"] = tailscale_environment_probe(f)
    out["1.0.0/153"] = forward_takeover_probe(f)
    kitty = kitty_file_error_probe(f)
    if kitty["status"] != "untested":
        out["1.0.0/231"] = kitty
    links = html_link_schemes_probe(f)
    if links["status"] != "untested":
        out["1.0.0/88"] = links
    quota = upload_disk_reserve_probe(f)
    if quota["status"] != "untested":
        out["1.0.0/201"] = quota
    large = slow_control_request_probe(f)
    if large["status"] != "untested":
        out["1.0.0/124"] = large
    out["1.0.0/237"] = bootstrap_terminal_ticket_probe(f)
    out.update(api_compatibility_probes(f))
    motion = terminal_motion_probe(f)
    if motion["status"] != "untested":
        out["1.0.0/111"] = motion
    out["1.0.0/177"] = terminal_catchup_probe(f)
    bootstrap = bootstrap_destroy_probe(f)
    if bootstrap["status"] != "untested":
        out["1.0.0/128"] = bootstrap
    out["1.0.0/165"] = forward_release_probe(f)
    for key, run in (("38", resume_job_probe), ("58", prompt_hook_probe), ("59", resume_startup_interrupt_probe)):
        result = run(f)
        if result["status"] != "untested":
            out[f"1.0.0/{key}"] = result
    python = python_resume_fixture(f)
    if python["status"] != "untested":
        out["1.0.0/44"] = python
    probe = resume_records_fixture(f)
    if probe["status"] != "untested":
        out["1.0.0/69"] = probe

    f.calls = []
    if sys.platform == "darwin":
        unsupported = f.call("server", "install", "--user")
        valid = (unsupported["exit"] == 1
                 and unsupported["stderr"].startswith('Error: Run "rex server start"')
                 and "not supported on macOS" in unsupported["stderr"])
        out["1.0.0/187"] = dict(status="pass" if valid else "fail", calls=f.calls,
                               detail="On macOS, server install rejects the operation and starts its diagnostic with rex server start.")

    f.calls = []
    config = f.path / "config/release-exit.lua"
    config.write_text('os.exit(37)\n')
    checked = f.call("config", "check", str(config), "--json")
    exited = f.call("do", "-s", f.sid, "-e", "os.exit(37); error('continued')")
    stopped = f.call("do", "-s", f.sid, "-e", "rex.stop(37); error('continued')")
    live = f.call("server", "status", "--json")
    valid = (checked["exit"] == 1 and "os.exit" in checked["stdout"]
             and exited["exit"] == stopped["exit"] == 37 and live["exit"] == 0)
    out["1.0.0/17"] = dict(status="pass" if valid else "fail", calls=f.calls,
                         detail="An init.lua config check reports os.exit as an error; in rex do, os.exit and rex.stop both return 37 without stopping the private server.")

    f.calls = []
    valid = True
    for expression, payload, expected in (
        ("dofile()", 'print("queue-dofile")\n', "queue-dofile"),
        ("assert(loadfile())()", 'print("queue-loadfile")\n', "queue-loadfile"),
        ('print(io.read("*l"))', "queue-read\n", "queue-read"),
        ("for line in io.lines() do print(line) end", "queue-lines\n", "queue-lines"),
        ('print(io.stdin:read("*l"))', "queue-stdin\n", "queue-stdin"),
    ):
        config.write_text(expression + "\n")
        config_result = f.call("config", "check", str(config), "--json")
        args = ("do", "-s", f.sid, "-e", expression)
        proc = subprocess.run(f.argv(*args), cwd=f.path, env=f.env, capture_output=True, text=True,
                              input=payload, timeout=5)
        f.calls.append(dict(args=args, stdin=payload, exit=proc.returncode, stdout=proc.stdout, stderr=proc.stderr))
        valid &= config_result["exit"] == 1 and proc.returncode == 0 and proc.stdout.strip() == expected
    out["1.0.0/18"] = dict(status="pass" if valid else "fail", calls=f.calls,
                         detail="All five stdin readers fail in config check and consume an exact piped marker in rex do.")

    f.calls = []
    module = f.path / "config/queue_neighbor.lua"
    module.write_text('return "queue-local-module"\n')
    (f.path / "queue_outside.lua").write_text('return "wrong-cwd"\n')
    (f.path / "tmp/queue_outside.lua").write_text('return "wrong-lua-path"\n')
    script = f.path / "config/queue_require.lua"
    script.write_text("""assert(require("queue_neighbor")=="queue-local-module")
local ok,err=pcall(require,"queue_outside")
assert(not ok and tostring(err):find("package.path",1,true),tostring(err))
""")
    try:
        f.env["LUA_PATH"] = str(f.path / "tmp/?.lua")
        checked = f.call("config", "check", str(script), "--json")
        scripted = f.call("do", "-s", f.sid, str(script))
    finally:
        del f.env["LUA_PATH"]
    out["1.0.0/80"] = dict(status="pass" if checked["exit"] == scripted["exit"] == 0 else "fail", calls=f.calls,
                         detail="Config check and rex do find a sibling module, reject a module present in both cwd and LUA_PATH, and suggest package.path.")

    f.calls = []
    payload = ["queue-" + str(i).zfill(4) + "-" + "x" * 78 for i in range(1024)]
    source = ("local items=rex.args.items; assert(#items==1024); "
              'for i,v in ipairs(items) do assert(v==string.format("queue-%04d-",i-1)..string.rep("x",78)) end')
    body = json.dumps({"items": payload})
    result = f.call("do", "-s", f.sid, "-e", source, "--args", body)
    status, detail = expect(f, result, lambda _: len(body) > 65536,
                            "Passes a JSON pick list above 64 KiB in --args and verifies every item inside Lua; the 1 MiB ceiling was not tested.")
    out["1.0.0/119"] = out["1.0.0/120"] = dict(status=status, detail=detail, calls=f.calls)

    f.calls = []
    help_result = f.call("do", "--help")
    sent = f.path / "queue-sent-stdin"
    payload = ("queue-piped-stdin-" + "x" * 78 + "\n") * 1024
    receiver = "/bin/stty raw -echo; printf queue-stdin-ready; exec /usr/bin/head -c \"$1\" > \"$2\""
    made = f.parse(f.call("run", "-s", f.sid, "--json", "--keep-open", "--shell=none", "--",
                          "/bin/sh", "-c", receiver, "queue-receiver", str(len(payload)), str(sent))) or {}
    block = next(iter(made.get("block_ids", [])), None)
    valid = False
    if block:
        try:
            for _ in range(10):
                if "queue-stdin-ready" in f.call("capture", "-s", f.sid, "-b", block, "--trim")["stdout"]:
                    args = ("send", "-s", f.sid, "-b", block)
                    proc = subprocess.run(f.argv(*args), cwd=f.path, env=f.env, capture_output=True, text=True,
                                          input=payload, timeout=5)
                    f.calls.append(dict(args=args, stdin_bytes=len(payload), stdin_sha256=hashlib.sha256(payload.encode()).hexdigest(),
                                        exit=proc.returncode, stdout=proc.stdout, stderr=proc.stderr))
                    if proc.returncode == 0:
                        waited = f.call("wait", "-s", f.sid, block)
                        valid = waited["exit"] == 0 and sent.is_file() and sent.read_bytes() == payload.encode()
                    break
                time.sleep(.05)
        finally:
            f.api("block.close", session_id=f.sid, block_id=block)
    out["1.0.0/121"] = dict(status="pass" if valid and help_result["exit"] == 0
                           and re.search(r"@FILE(?:,| to read one,) or - for stdin", help_result["stdout"]) else "fail",
                           calls=f.calls, detail="rex do help recommends @FILE or stdin, and rex send from stdin delivers more than 64 KiB byte-for-byte to a private raw PTY.")

    f.calls = []
    process = f.parse(f.call("run", "-s", f.sid, "--json", "--shell=none", "--keep-open",
                             "--", "/bin/sh", "-c", "exit 37")) or {}
    block = next(iter(process.get("block_ids", [])), None)
    valid = False
    if block:
        try:
            waited = f.call("wait", "-s", f.sid, block)
            result = f.call("api", "call", "-s", f.sid, "com.superlogical.terminal.process",
                            json.dumps({"block_id": block, "args": {}}))
            last_exit = (f.parse(result) or {}).get("last_exit")
            valid = waited["exit"] == 37 and isinstance(last_exit, dict) and last_exit.get("exit_code") == 37
        finally:
            f.api("block.close", session_id=f.sid, block_id=block)
    out["mac-0.1.0-preview.6/31"] = dict(status="pass" if valid else "fail", calls=f.calls,
                                       detail="On later Stable, terminal.process reports the exact status of the exited child in last_exit.")

    f.calls = []
    script = f.path / "config/release-script.lua"
    script.write_text('print("queue-release-file")\n')
    from_file = f.call("do", "-s", f.sid, str(script))
    inline = f.call("do", "-s", f.sid, "-e", 'print("queue-release-inline")')
    valid = (from_file["exit"] == inline["exit"] == 0 and from_file["stdout"].strip() == "queue-release-file"
             and inline["stdout"].strip() == "queue-release-inline")
    out["mac-0.1.0-preview.10/18"] = dict(status="pass" if valid else "fail", calls=f.calls,
                                        detail="Later Stable executes a Lua file by path and a separate inline -e script; verifies both exact markers.")

    f.calls = []
    key_config = f.path / "config/release-keys.lua"
    keys = ("[IntlBackslash]", "[IntlRo]", "[IntlYen]")
    key_config.write_text("\n".join(f'rex.bind("{key}", "pane.split")' for key in keys))
    result = f.call("config", "check", str(key_config), "--json")
    status, detail = expect(f, result, lambda _: (f.parse(result) or {}).get("bindings") == len(keys),
                            "Config accepts three physical position bindings for ISO and JIS layouts; native keyboard delivery was not checked.")
    out["1.0.0/149"] = dict(status=status, detail=detail, calls=f.calls)

    f.calls = []
    result = f.call("skill", "show")
    claims = {
        "48": (("run the program directly", "exec ./server", 'tab shows `dash` instead of `server`'),
               "The shipped skill recommends direct execution or exec inside sh -c and explains the effect on the tab title."),
        "115": (("rex -S ssh://HOST", "rex server install ssh://HOST"), "Shows both SSH CLI usage and the remote install example."),
        "164": (("forward open", "rex forward new", "rex forward share"), "The shipped guide describes opening, creating and sharing forwards."),
        "199": (("rex -S HOST COMMAND", "If a client refuses, show the user its message"),
                "The shipped guide gives a remote command and instructs agents to show a refusal to the user."),
        "211": (("rex hosts", "rex -S HOST COMMAND", "Client actions need Remote Control", "Client actions need the client open"),
                "The shipped guide gives both host commands and states both client-action prerequisites."),
    }
    for ordinal, (phrases, description) in claims.items():
        status, detail = expect(f, result, lambda r: all(phrase in r["stdout"] for phrase in phrases), description)
        out["1.0.0/" + ordinal] = dict(status=status, detail=detail, calls=f.calls)

    f.calls = []
    version = f.parse(f.call("version", "--json")) or {}
    live = f.parse(f.call("server", "status", "--json")) or {}
    revision = version.get("api_revision")
    out["mac-0.1.0-preview.16/30"] = dict(
        status="pass" if isinstance(revision, int) and revision > 0 and live.get("api_revision") == revision else "fail",
        detail="Later Stable's CLI and private server report the same nonzero API revision in JSON; no older-client negotiation tested.",
        calls=f.calls)

    f.calls = []
    listing = f.call("api", "list")
    description = f.call("api", "describe", "session.new_split")
    request = f.call("api", "call", "session.view", json.dumps({"session_id": f.sid}))
    size = f.call("block", "call", "-s", f.sid, "-b", f.block, "size")
    out["mac-0.1.0-preview.6/29"] = dict(
        status="pass" if (listing["exit"] == description["exit"] == 0 and "session.new_split" in listing["stdout"]
                          and "com.superlogical.terminal.size" in listing["stdout"]
                          and all(field in description["stdout"] for field in ("session_id", "anchor_id", "direction"))
                          and (f.parse(request) or {}).get("session_id") == f.sid
                          and (f.parse(size) or {}).get("columns", 0) > 0) else "fail",
        calls=f.calls, detail="Later Stable lists server and terminal methods, describes split schema fields, applies raw JSON to session.view and reads the named block's size.")

    f.calls = []
    timeout = f.call("--help")
    status, detail = expect(f, timeout, lambda r: bool(re.search(r"--timeout\s+[^\n]+\b10s\b", r["stdout"])),
                            "Later Stable root help advertises a global --timeout with the 10s default; actual timeout is exercised separately.")
    out["mac-0.1.0-preview.6/30"] = dict(status=status, detail=detail, calls=f.calls)

    f.calls = []
    code = """local r=assert(rex.exec({"/bin/sh","-c","printf queue-exec; exit 7"}))
      assert(r.stdout=="queue-exec" and r.code==7 and not r.ok)"""
    result = f.call("do", "-s", f.sid, "-e", code)
    status, detail = expect(f, result, lambda _: True,
                            "Later Stable rex.exec returns exact stdout and an unsuccessful child exit status without raising.")
    out["mac-0.1.0-preview.15/20"] = dict(status=status, detail=detail, calls=f.calls)

    f.calls = []
    code = """local command=assert(rex.exec({"/usr/bin/printf","queue-lua-capabilities"}))
      assert(command.ok and command.stdout=="queue-lua-capabilities")
      assert(rex.json.decode(rex.json.encode({marker=command.stdout,n=37})).n==37)
      local ticks=0
      local timer
      timer=rex.every(.02,function()
        ticks=ticks+1
        if ticks==2 then timer:cancel() end
      end)
      rex.after(.15,function()
        assert(ticks==2 and not timer:active())
        print("queue-lua-capabilities")
        rex.stop(0)
      end)"""
    result = f.call("do", "-s", f.sid, "--for", "1s", "-e", code)
    status, detail = expect(f, result, lambda r: "queue-lua-capabilities" in r["stdout"].splitlines(),
                            "Later Stable executes a command, round-trips JSON, runs two repeating callbacks and observes cancellation in a one-shot callback.")
    out["mac-0.1.0-preview.15/1"] = dict(status=status, detail=detail, calls=f.calls)

    f.calls = []
    primary = f.parse(f.call("block", "call", "-s", f.sid, "-b", f.block, "modes")) or {}
    created = f.parse(f.call("run", "-s", f.sid, "--json", "--shell=none", "--",
                             "/bin/sh", "-c", 'printf "\033[?1049h\033[?2004h"; exec /bin/cat')) or {}
    block = next(iter(created.get("block_ids", [])), None)
    valid = False
    if block:
        try:
            for _ in range(5):
                mode = f.parse(f.call("block", "call", "-s", f.sid, "-b", block, "modes")) or {}
                valid = (primary.get("screen") == "primary" and mode.get("screen") == "alternate"
                         and any(item.get("name") == "bracketed_paste" and item.get("set") is True
                                 for item in mode.get("modes", [])))
                if valid:
                    break
                time.sleep(.05)
        finally:
            f.api("block.close", session_id=f.sid, block_id=block)
    out["mac-0.1.0-preview.16/36"] = dict(status="pass" if valid else "fail", calls=f.calls,
                                        detail="Later Stable reports primary and alternate screens and the enabled bracketed-paste mode; idle wakeup was not measured.")

    f.calls = []
    status, detail = terminal_process_event(f, "terminal.ports_changed",
                                           ["/usr/bin/nc", "-l", "127.0.0.1", "{port}"], verify_ports=True)
    out["1.0.0/151"] = dict(status=status, detail=detail, calls=f.calls)

    f.calls = []
    code = """import fcntl, struct, termios
rows, cols, width, height = struct.unpack("HHHH", fcntl.ioctl(0, termios.TIOCGWINSZ, b"\\0" * 8))
print("queue-winsize", rows, cols, width, height)"""
    made = f.parse(f.call("run", "-s", f.sid, "--json", "--keep-open", "--shell=none", "--",
                          sys.executable, "-I", "-S", "-c", code)) or {}
    block = next(iter(made.get("block_ids", [])), None)
    valid = False
    if block:
        try:
            waited = f.call("wait", "-s", f.sid, block)
            capture = f.call("capture", "-s", f.sid, "-b", block, "--trim")
            size = re.search(r"^queue-winsize (\d+) (\d+) (\d+) (\d+)$", capture["stdout"], re.M)
            valid = waited["exit"] == capture["exit"] == 0 and size and all(int(field) > 0 for field in size.groups())
        finally:
            f.api("block.close", session_id=f.sid, block_id=block)
    out["1.0.0/190"] = dict(status="pass" if valid else "fail", calls=f.calls,
                           detail="The first TIOCGWINSZ issued by a new terminal's program returns nonzero rows, columns, pixel width and pixel height without any resize.")

    with tempfile.TemporaryDirectory(prefix="q", dir=f.path.parent) as path:
        child = Fixture(f.binary, Path(path), f.trace)
        result = child.call("skill", "setup")
        installed = child.path / "home/.agents/skills/rex/SKILL.md"
        status, detail = expect(child, result, lambda r: installed.is_file()
                                and b"Rex" in installed.read_bytes() and "~/.agents/skills/rex" in r["stdout"],
                                "Unqualified skill setup succeeds in a fresh private HOME with no known agent configured and writes the Rex skill in ~/.agents/skills/rex.")
        out["1.0.0/210"] = out["1.0.0/227"] = dict(status=status, detail=detail, calls=child.calls)

    f.calls = []
    created = f.parse(f.call("run", "-s", f.sid, "--json", "--shell=none", "--",
                             "/bin/sh", "-c", 'command -v rex; exec /bin/cat')) or {}
    block = next(iter(created.get("block_ids", [])), None)
    valid = False
    if block:
        try:
            capture = f.call("capture", "-s", f.sid, "-b", block, "--trim")
            valid = capture["exit"] == 0 and any(line.endswith("/rex") and line.startswith("/")
                                                  for line in capture["stdout"].splitlines())
        finally:
            f.api("block.close", session_id=f.sid, block_id=block)
    out["mac-0.1.0-preview.7/29"] = dict(status="pass" if valid else "fail", calls=f.calls,
                                       detail="In a later Stable CLI-created terminal, command -v rex resolves to an absolute executable path absent from the runner's initial PATH.")

    f.calls = []
    path = f.path / "home/.zprofile"
    path.write_text("export QUEUE_LOGIN_PROFILE=fixture-zprofile\n")
    try:
        created = f.parse(f.call("run", "-s", f.sid, "--json", "--shell=/bin/zsh", "--keep-open", "--",
                                 "/usr/bin/printenv", "QUEUE_LOGIN_PROFILE")) or {}
        block = next(iter(created.get("block_ids", [])), None)
        valid = False
        if block:
            try:
                f.call("wait", "-s", f.sid, block)
                captured = f.call("capture", "-s", f.sid, "-b", block, "--trim")
                valid = captured["exit"] == 0 and "fixture-zprofile" in captured["stdout"].splitlines()
            finally:
                f.api("block.close", session_id=f.sid, block_id=block)
    finally:
        path.unlink(missing_ok=True)
    out["1.0.0/294"] = dict(status="pass" if valid else "fail", calls=f.calls,
                          detail="A new non-interactive zsh terminal sees an environment variable set only in its private login profile; other shells were not tested.")

    f.calls = []
    statuses = [cli(f, "rex " + name, "--interactive")[0] for name in
                ("run", "split", "new", "session new", "window new")]
    out["1.0.0/205"] = dict(status="pass" if all(status == "pass" for status in statuses) else "fail",
                          calls=f.calls, detail="All five terminal creation commands read the private zshrc with --interactive; each pane prints its exported sentinel.")

    config = f.path / "config/release-report.lua"
    config.write_text('rex.set("resume.trust.queue", {command={"/bin/cat"}, dir="/tmp", flags={["--fixture"]="keep"}})\n'
                      'rex.set("resume.trust.codex", false)\n')
    f.calls = []
    text = f.call("config", "check", str(config))
    result = f.call("config", "check", str(config), "--json")
    report = f.parse(result) or {}
    rules = {entry.get("name"): entry for entry in report.get("resume_rules", [])}
    custom = rules.get("queue", {}).get("rule", {})
    valid = (text["exit"] == 0 and all(name in text["stdout"] for name in ("queue", "claude", "codex", "opencode"))
             and {"queue", "claude", "opencode"}.issubset(rules) and "codex" not in rules
             and "codex" in json.dumps(report.get("resume_rules_omitted", []))
             and custom.get("command") == ["/bin/cat"] and "/tmp" in json.dumps(custom.get("dir"))
             and "--fixture" in json.dumps(custom.get("flags")))
    status, detail = expect(f, result, lambda _: valid,
                            "Text and JSON list built-ins and a custom rule; JSON includes its command, directory, flag and omitted Codex rule.")
    out["1.0.0/68"] = dict(status=status, detail=detail, calls=f.calls)

    f.calls = []
    config.write_text('rex.set("resume.trust.queue", {command={"/bin/cat"}})\n'
                      'rex.set("resume.trust.queue.env.QUEUE_HOME", "keep")\n')
    result = f.call("config", "check", str(config), "--json")
    rules = {entry["name"]: entry for entry in (f.parse(result) or {}).get("resume_rules", [])}
    kept = {"queue": "QUEUE_HOME", "claude": "CLAUDE_CONFIG_DIR", "codex": "CODEX_HOME",
            "pi": "PI_CODING_AGENT_DIR", "gemini": "GEMINI_CLI_HOME",
            "opencode": "OPENCODE_DB", "crush": "CRUSH_DATA_DIR"}
    status, detail = expect(f, result, lambda _: all(
        name in rules and var in rules[name].get("kept_env", []) for name, var in kept.items()),
        "Config check JSON reports the custom kept_env and all six named built-ins; actual process restart was not exercised.")
    out["1.0.0/36"] = dict(status=status, detail=detail, calls=f.calls)
    for ordinal, commands in (("43", {"vibe": ["vibe", "--resume"]}),
                              ("57", {"pi": ["pi", "--session"], "gemini": ["gemini", "--resume"],
                                      "copilot": ["copilot", "--resume"], "crush": ["crush", "--session"]})):
        status, detail = expect(f, result, lambda _: all(
            name in rules and rules[name].get("rule", {}).get("command", [])[:2] == prefix
            for name, prefix in commands.items()),
            "The shipped config reports the expected launch command for " + ", ".join(commands)
            + "; no agent process or session restart was exercised.")
        out["1.0.0/" + ordinal] = dict(status=status, detail=detail, calls=f.calls)

    f.calls = []
    with tempfile.TemporaryDirectory(prefix="q", dir=f.path.parent) as path:
        child = Fixture(f.binary, Path(path), f.trace)
        child.env["CLAUDE_CONFIG_DIR"] = str(child.path / "home/claude")
        child.env["CODEX_HOME"] = str(child.path / "home/codex")

        def setup(agent, *flags):
            return child.call("skill", "setup", "--agent", agent, *flags)

        def naming():
            report = child.parse(child.call("skill", "status", "--json")) or {}
            return {entry["id"]: entry.get("session_naming") for entry in report.get("harnesses", [])}

        help_output = child.call("skill", "setup", "--help")
        base = setup("claude")
        default = naming()
        enable = setup("claude", "--session-naming")
        repeat = setup("claude")
        retained = naming()
        setup_codex = setup("codex", "--session-naming=false")
        before = child.path / "home/codex/hooks.json"
        original = before.read_bytes() if before.is_file() else None
        child.env["CLAUDE_CONFIG_DIR"] = str(child.path / "home/claude-2")
        second = setup("claude")
        copied = naming()
        out["1.0.0/298"] = dict(status="pass" if (help_output["exit"] == 0 and "--session-naming" in help_output["stdout"]
                                               and default.get("claude") is False and retained.get("claude") is True) else "fail",
                               detail="Setup help lists --session-naming and status JSON reports false before opting in and true afterward.",
                               calls=child.calls[:7])
        out["1.0.0/282"] = dict(status="pass" if (base["exit"] == enable["exit"] == repeat["exit"] == 0
                                               and default.get("claude") is False and retained.get("claude") is True) else "fail",
                               detail="First Claude setup has naming off; rerunning without the flag after enabling preserves the opt-in.",
                               calls=child.calls[:7])
        if original is not None:
            out["1.0.0/150"] = dict(status="pass" if b"Loading Rex terminal context" in original else "fail",
                                   detail="A fresh Codex setup writes the friendly label in hooks.json; migration was not tested.",
                                   calls=child.calls[:7])
            out["1.0.0/47"] = dict(status="pass" if (setup_codex["exit"] == second["exit"] == 0
                                                   and copied.get("codex") is False and before.read_bytes() == original) else "fail",
                                  detail="Setup in a second Claude directory leaves the existing Codex naming setting and hook bytes unchanged; no agent approval UI was checked.",
                                  calls=child.calls)
    return out


def gateway_errors(f):
    class Gateway(http.server.BaseHTTPRequestHandler):
        def do_GET(self):
            body = b"queue-private-gateway-reason"
            self.send_response(self.server.response_status)
            self.send_header("Content-Type", "text/plain")
            self.send_header("Content-Length", str(len(body)))
            self.end_headers()
            self.wfile.write(body)

        do_POST = do_GET

        def log_message(self, *_):
            pass

    valid = True
    with http.server.ThreadingHTTPServer(("127.0.0.1", 0), Gateway) as server:
        endpoint = f"http://127.0.0.1:{server.server_port}"
        worker = threading.Thread(target=server.serve_forever, daemon=True)
        worker.start()
        try:
            for code in (502, 503, 504):
                server.response_status = code
                for command in (("server", "status"), ("ls",), ("new", "queue-proxy"), ("whoami",)):
                    proc = subprocess.run([f.binary, "-S", endpoint, "--autostart=false", "--timeout", "750ms", *command],
                                          cwd=f.path, env=f.env, capture_output=True, text=True, timeout=4)
                    f.calls.append(dict(args=["-S", endpoint, *command], response_status=code,
                                        exit=proc.returncode, stdout=proc.stdout, stderr=proc.stderr))
                    valid &= proc.returncode != 0 and "queue-private-gateway-reason" in proc.stderr
        finally:
            server.shutdown()
            worker.join()
    return dict(status="pass" if valid else "fail", calls=f.calls,
                detail="All four documented CLI commands preserve the exact synthetic reason from each private HTTP 502/503/504 response.")


def log_level_probes(f):
    calls = []
    debug_calls = []
    valid = True
    clean = True
    names = ("debug", "info", "warn", "error")
    for mode in ("run", "start"):
        for level in names:
            with tempfile.TemporaryDirectory(prefix="q", dir=f.path.parent) as path:
                child = Fixture(f.binary, Path(path), f.trace.with_name(f"release-log-{mode}-{level}.log"))
                state = child.path / "state"
                flags = ("-v", "--log-level", level, "--log-format", "json")
                if mode == "run":
                    with child.server(*flags, setup=False) as proc:
                        results = [child.call("version"), child.call("ls"), child.api("server.status")]
                        stopped = child.call("server", "stop")
                        proc.wait(timeout=3)
                    log = child.trace.read_text()
                    child.calls.append(dict(args=["server", "run", *flags], exit=proc.returncode,
                                            stdout=log, stderr=""))
                else:
                    started = child.call("server", "start", "--state-dir", str(state),
                                         "--config", str(child.config), "--json", *flags)
                    try:
                        results = [started, child.call("version"), child.call("ls"), child.api("server.status")]
                        read = child.call("server", "logs", "--state-dir", str(state), "--all")
                        log = read["stdout"]
                        results.append(read)
                    finally:
                        stopped = child.call("server", "stop", "--state-dir", str(state))
                lines = log.splitlines()
                levels = set()
                for line in lines:
                    try:
                        levels.add(str(json.loads(line).get("level", "")).lower())
                    except (ValueError, AttributeError):
                        valid = False
                allowed = set(names[names.index(level):])
                valid &= (all(r["exit"] == 0 for r in results) and stopped["exit"] == 0
                          and levels <= allowed and (level not in {"debug", "info"} or level in levels))
                if level == "debug":
                    clean &= (all(r["exit"] == 0 for r in results) and bool(lines)
                              and "websocket control ended unexpectedly" not in log.lower())
                    debug_calls.extend(child.calls)
                calls.extend(child.calls)
    return {
        "1.0.0/132": dict(status="pass" if valid else "fail", calls=calls,
                          detail="Checks all four explicit log levels and suppression below each threshold even with -v in both server modes."),
        "1.0.0/129": dict(status="pass" if clean else "fail", calls=debug_calls,
                          detail="Checks both server modes' debug logs for the unexpected WebSocket control warning after ordinary CLI and API commands."),
    }


def crash_restore_probes(f):
    with tempfile.TemporaryDirectory(prefix="q", dir=f.path.parent) as path:
        child = Fixture(f.binary, Path(path), f.trace.with_name("release-crash.log"))
        initial = child.path / "initial"
        changed = child.path / "changed"
        initial.mkdir()
        changed.mkdir()
        with child.server("--restore=true") as proc:
            keep = child.parse(child.call("window", "new", "-s", child.sid, "--json",
                                          "--cwd", str(initial), "--", "/bin/bash", "--noprofile", "--norc")) or {}
            discard = child.parse(child.call("window", "new", "-s", child.sid, "--json",
                                             "--", "/bin/bash", "--noprofile", "--norc")) or {}
            keep_id = next(iter(keep.get("block_ids", [])), None)
            discard_id = next(iter(discard.get("block_ids", [])), None)
            if keep_id and discard_id:
                time.sleep(1.5)
                sent = child.call("send", "-b", keep_id, f'cd "{changed}"; /bin/pwd\n')
                confirmed = False
                for _ in range(5):
                    capture = child.call("capture", "-b", keep_id, "--trim")
                    if str(changed.resolve()) in capture["stdout"].splitlines():
                        confirmed = sent["exit"] == capture["exit"] == 0
                        break
                    time.sleep(.05)
                time.sleep(1.2)
                closed = child.api("session.close_window", session_id=child.sid, window_id=discard["window_id"])
                proc.kill()
                proc.wait(timeout=3)
                child.calls.append(dict(args=["kill", "-KILL", proc.pid], exit=0, stdout="", stderr=""))
        child.sock.unlink(missing_ok=True)
        cwd_ok = closed_ok = False
        if keep_id and discard_id:
            with child.server("--restore=true", setup=False):
                listed = child.parse(child.api("session.list_blocks", session_id=child.sid)) or {}
                ids = {block["block_id"] for block in listed.get("blocks", [])}
                closed_ok = closed["exit"] == 0 and keep_id in ids and discard_id not in ids
                discard_placement = next((block.get("placement") for block in listed.get("blocks", [])
                                          if block["block_id"] == discard_id), None)
                child.call("send", "-b", keep_id, "/bin/pwd; echo queue-restored-cwd\n")
                for _ in range(10):
                    capture = child.call("capture", "-b", keep_id, "--trim")
                    lines = capture["stdout"].splitlines()
                    cwd_ok = (confirmed and capture["exit"] == 0
                              and any(a == str(changed.resolve()) and b == "queue-restored-cwd"
                                      for a, b in zip(lines, lines[1:])))
                    if cwd_ok:
                        break
                    time.sleep(.05)
        return {
            "1.0.0/84": dict(status="pass" if cwd_ok else "fail", calls=child.calls,
                            detail="Changes the cwd in a private bash terminal, waits 1.2 seconds after confirming it, kills its server, and checks an exact fresh pwd result after restore. Does not measure new-pane persistence latency."),
            "1.0.0/139": dict(status="pass" if closed_ok else "fail", calls=child.calls,
                             detail="Closes a terminal window then immediately kills the private server. After restore lists all blocks, including detached blocks, to check the kept pane remains and the closed one is absent."
                             + (f" The closed block returned with placement={discard_placement}." if
                                keep_id and discard_id and discard_placement else "")),
        }


def interrupted_status_probe(f):
    valid = True
    f.calls = []
    for state in ("working", "blocked"):
        ident = f"queue-interrupt-{state}"
        command = f"printf '\\033]7501;state={state}:id={ident}\\007'; exec /bin/cat"
        made = f.parse(f.call("run", "-s", f.sid, "--json", "--shell=none", "--keep-open",
                              "--", "/bin/sh", "-c", command)) or {}
        block = next(iter(made.get("block_ids", [])), None)
        if not block:
            valid = False
            continue
        try:
            selector = ("-s", f.sid, "-b", block)
            reported = False
            for _ in range(10):
                status = f.parse(f.call("block", "call", *selector, "program_status")) or {}
                reported = any(item.get("id") == ident and item.get("state") == state
                               for item in status.get("records", []))
                if reported:
                    break
                time.sleep(.05)
            stopped = f.call("send-key", *selector, "ctrl+c")
            cleared = False
            for _ in range(10):
                status = f.parse(f.call("block", "call", *selector, "program_status"))
                if isinstance(status, dict) and not any(item.get("id") == ident
                                                        for item in status.get("records", [])):
                    cleared = True
                    break
                time.sleep(.05)
            valid &= reported and stopped["exit"] == 0 and cleared
        finally:
            f.api("block.close", session_id=f.sid, block_id=block)
    return dict(status="pass" if valid else "fail", calls=f.calls,
                detail="For both working and blocked, a terminal without shell integration reports an exact OSC 7501 record then receives Ctrl+C. Asserts record removal through the block API; the Activity UI was not exercised.")


def concurrent_terminal_probe(f):
    f.calls = []
    count = 20

    def start(index):
        return f.call("run", "-s", f.sid, "--json", "--shell=none", "--wait",
                      "--", "/bin/sh", "-c", f"/bin/sleep .2; exit {index}")

    with ThreadPoolExecutor(max_workers=count) as pool:
        created = list(pool.map(start, range(1, count + 1)))
    blocks = set()
    statuses = []
    for index, call in enumerate(created, 1):
        try:
            result, _ = json.JSONDecoder().raw_decode(call["stdout"].lstrip())
        except ValueError:
            continue
        if result.get("block_ids"):
            blocks.update(result["block_ids"])
            statuses.append(call["exit"] == index)
    valid = len(blocks) == len(statuses) == count and all(statuses)
    return dict(status="pass" if valid else "fail", calls=f.calls,
                detail="Starts 20 terminals concurrently on macOS and asserts that each creates a unique block and executes its child to the expected exit status. One bounded burst; not a measurement of rare startup failures.")


def inaccessible_cwd_probe(f):
    f.calls = []
    denied = f.path / "denied-cwd"
    denied.mkdir(mode=0)
    try:
        created = f.parse(f.call("run", "-s", f.sid, "--json", "--shell=none", "--keep-open",
                                  "--cwd", str(denied), "--", "/bin/sh", "-c",
                                  'echo "queue-fallback=$PWD"; echo "queue-home=$HOME"')) or {}
        block = next(iter(created.get("block_ids", [])), None)
        valid = False
        if block:
            try:
                for _ in range(10):
                    captured = f.call("capture", "-b", block, "--trim")
                    lines = captured["stdout"].splitlines()
                    home = str((f.path / "home").resolve())
                    valid = (captured["exit"] == 0 and "queue-fallback=" + home in lines
                             and "queue-home=" + home in lines)
                    if valid:
                        break
                    time.sleep(.05)
            finally:
                f.api("block.close", session_id=f.sid, block_id=block)
    finally:
        denied.chmod(0o700)
    return dict(status="pass" if valid else "fail", calls=f.calls,
                detail="Requests a mode-000 fixture directory and checks the terminal actually runs in its private HOME, comparing exact cwd and HOME markers.")


def close_nohup_probe(f):
    f.calls = []
    made = f.parse(f.call("run", "-s", f.sid, "--json", "--shell=none", "--",
                           "/bin/sh", "-c",
                           '/usr/bin/nohup /bin/sleep 15 </dev/null >/dev/null 2>&1 & '
                           'printf "queue-nohup=%s\\n" "$!"; wait')) or {}
    block = next(iter(made.get("block_ids", [])), None)
    valid = False
    if block:
        for _ in range(10):
            captured = f.call("capture", "-b", block, "--trim")
            match = re.search(r"(?m)^queue-nohup=([0-9]+)$", captured["stdout"])
            if captured["exit"] == 0 and match:
                break
            time.sleep(.05)
        pid = match[1] if match else None

        def process():
            return subprocess.run(["/bin/ps", "-p", pid, "-o", "state=,command="],
                                  cwd=f.path, env=f.env, capture_output=True, text=True, timeout=2)

        before = process() if pid else None
        if before:
            f.calls.append(dict(args=before.args, exit=before.returncode, stdout=before.stdout, stderr=before.stderr))
        closed = f.api("block.close", session_id=f.sid, block_id=block)
        if before:
            for _ in range(15):
                after = process()
                f.calls.append(dict(args=after.args, exit=after.returncode, stdout=after.stdout, stderr=after.stderr))
                if after.returncode == 1 and not after.stdout.strip():
                    valid = (closed["exit"] == before.returncode == 0 and "/bin/sleep 15" in before.stdout)
                    break
                time.sleep(.1)
    return dict(status="pass" if valid else "fail", calls=f.calls,
                detail="Starts a bounded nohup child from a non-job-control shell, verifies its exact PID/command, closes the private block and checks that child is gone within 1.5 seconds. Does not cover a child spawned during shutdown.")


def final_event_probe(f):
    with tempfile.TemporaryDirectory(prefix="q", dir=f.path.parent) as path:
        child = Fixture(f.binary, Path(path), f.trace.with_name("release-final-event.log"))
        with child.server() as server:
            argv = ["events", "--all", "--json"]
            proc = subprocess.Popen(child.argv(*argv), cwd=child.path, env=child.env,
                                    stdout=subprocess.PIPE, stderr=subprocess.PIPE, text=True)
            created = {}
            stopped = {"exit": None}
            try:
                time.sleep(.25)
                created = child.parse(child.api("session.new_window", session_id=child.sid,
                                                layout=fixture_layout(), window_label="queue-final-event")) or {}
                stopped = child.call("server", "stop")
                server.wait(timeout=4)
                stdout, stderr = proc.communicate(timeout=4)
            except subprocess.TimeoutExpired:
                if proc.poll() is None:
                    proc.kill()
                stdout, stderr = proc.communicate(timeout=3)
            finally:
                if proc.poll() is None:
                    proc.kill()
                    proc.wait(timeout=3)
            child.calls.append(dict(args=argv, exit=proc.returncode, stdout=stdout, stderr=stderr))
            child.calls.append(dict(args=["wait for foreground server"], exit=server.returncode,
                                    stdout="", stderr=""))
        win = created.get("window_id")
        events = [json.loads(line) for line in stdout.splitlines() if line.startswith("{")]
        events = [event["payload"]["event"] if event["type"] == "session_event" else event for event in events]
        valid = bool(win and stopped["exit"] == 0 and any(
            event["type"] == "window_created" and event["payload"].get("window_id") == win for event in events))
        return dict(status="pass" if valid else "fail", calls=child.calls,
                    detail="Starts a private rex events subscriber, creates a known window and immediately asks the server to stop. Asserts delivery of the exact window event; the subscriber's separate shutdown exit is recorded. One sample does not rule out intermittent loss.")


def terminal_motion_probe(f):
    f.calls = []
    output = f.path / "terminal-motion"
    cmd = ('stty raw -echo; printf "\\033[?1004h\\033[?1003h\\033[?1006h"; '
           'echo queue-motion-ready; exec /bin/cat >' + shlex.quote(str(output)))
    made = f.parse(f.call("run", "-s", f.sid, "--json", "--shell=none", "--", "/bin/sh", "-c", cmd)) or {}
    block = next(iter(made.get("block_ids", [])), None)
    if not block:
        return dict(status="untested", calls=f.calls, detail="Could not start the private terminal input recorder.")
    selector = {"session_id": f.sid, "block_id": block}
    expected = b"\x1b[O\x1b[I\x1b[<35;5;3M\x1b[<35;6;3M"
    try:
        for _ in range(20):
            capture = f.call("capture", "-b", block, "--trim")
            if capture["exit"] == 0 and "queue-motion-ready" in capture["stdout"].splitlines() and output.exists():
                break
            time.sleep(.025)
        else:
            return dict(status="untested", calls=f.calls, detail="Private terminal input recorder never became ready.")

        with control.Control().connect(f) as peer:
            attached = peer.call("session.attach", session_id=f.sid)
            resized = peer.call("com.superlogical.terminal.resize", **selector, args={"columns": 80, "rows": 24})
            events = [("focus", {"action": action}) for action in ("out", "out", "in", "in")]
            events += [("mouse", {"action": "motion", "x": x, "y": 2}) for x in (4, 4, 5, 5)]
            accepted = [peer.call("block.event", **selector, event={"type": kind, "payload": payload})
                        is not None for kind, payload in events]
            sentinel = b"queue-motion-end"
            ended = peer.call("com.superlogical.terminal.write", **selector, args={"data": sentinel.decode()})
            for _ in range(20):
                actual = output.read_bytes()
                if sentinel in actual:
                    break
                time.sleep(.025)
        valid = (attached is not None and resized is not None and all(accepted)
                 and ended is not None and actual == expected + sentinel)
        f.calls.append(dict(args=["read terminal input", str(output)], exit=0 if valid else 1,
                            stdout=actual.hex(), stderr=""))
        return dict(status="pass" if valid else "fail", calls=f.calls,
                    detail="Repeats each focus transition and each mouse motion within a cell. With focus "
                           "and SGR mouse reporting enabled, the raw PTY must receive exactly one focus-out, "
                           "one focus-in, and one motion for each of two cells before the input sentinel.")
    finally:
        f.api("block.close", **selector)


def api_compatibility_probes(f):
    f.calls = []
    version = f.parse(f.call("version", "--json")) or {}
    revision = version.get("api_revision")
    negotiation_ok = unknown_field_ok = isinstance(revision, int) and revision > 1
    if negotiation_ok:
        for offered in (1, revision + 1):
            extra = {"fixture_future_field": True}
            try:
                with control.Control().connect(f, api_revision=offered, hello_fields=extra) as peer:
                    negotiated = {key: peer.welcome.get(key) for key in
                                  ("type", "api_revision", "api_server_revision")}
                    valid = (negotiated["api_revision"] == min(offered, revision)
                             and negotiated["api_server_revision"] == revision)
                    f.calls.append(dict(args=["control hello", {"api_revision": offered, **extra}],
                                        exit=0 if valid else 1, stdout=json.dumps(negotiated), stderr=""))
                    attached = peer.call("session.attach", session_id=f.sid)
                    view = peer.call("session.view", session_id=f.sid, **extra) or {}
                    negotiation_ok &= valid and attached is not None and view.get("session_id") == f.sid
                    unknown_field_ok &= view.get("session_id") == f.sid and any(
                        window.get("window_id") == f.win for window in view.get("windows", []))
            except (OSError, EOFError, ValueError) as error:
                negotiation_ok = unknown_field_ok = False
                f.calls.append(dict(args=["control hello", {"api_revision": offered, **extra}],
                                    exit=1, stdout="", stderr=str(error)))
    return {
        "mac-0.1.0-preview.16/1": dict(status="pass" if negotiation_ok else "fail", calls=f.calls,
                                     detail="One private server negotiates both older and newer offered "
                                            "API revisions and serves each client's attached session view "
                                            "without restarting. No historical app build was used."),
        "mac-0.1.0-preview.9/24": dict(status="pass" if unknown_field_ok else "fail", calls=f.calls,
                                     detail="Two negotiated revisions accept an unknown field in hello "
                                            "and session.view while returning the exact private session "
                                            "and window IDs. Other methods were not checked."),
    }


def terminal_catchup_probe(f):
    f.calls = []
    protocol = "rex.data.terminal.v1"
    selector = {"session_id": f.sid, "block_id": f.block}
    first = b"queue-catchup-first"
    second = b"queue-catchup-second"
    final = b"queue-catchup-final"
    valid = False

    def read_until(ws, marker):
        received = bytearray()
        for _ in range(32):
            opcode, payload = ws.recv()
            if opcode == 9:
                ws.send(10, payload)
                continue
            if opcode != 2:
                raise ValueError(f"Expected binary terminal output, got opcode {opcode}")
            received.extend(payload)
            if received.count(marker) >= 2:
                return bytes(received)
        raise ValueError("Terminal marker missing from stream")

    def open_stream(stack, hello, description):
        ws = data_wire.WS(f.sock, "/api/data", protocol, stack)
        ws.send(2, hello)
        opcode, welcome = ws.recv()
        accepted = opcode == 2 and len(welcome) == 32 and welcome[0] == 0x81
        kind = welcome[:1].hex()
        if opcode == 2 and len(welcome) == 2 and welcome[0] == 0x82:
            kind += f" reason={welcome[1]:02x}"
        f.calls.append(dict(args=["ws /api/data", protocol, description], exit=0 if accepted else 1,
                            stdout=f"opcode={opcode} length={len(welcome)} type={kind}", stderr=""))
        if not accepted:
            raise ValueError("Terminal stream handshake was rejected")
        return ws, welcome[1:17]

    def write(peer, marker):
        if peer.call("com.superlogical.terminal.write", **selector, args={"data": marker.decode() + "\r"}) is None:
            raise ValueError("Could not send marker to the private terminal")

    def resume(token, offset):
        return b"\x02" + token + offset.to_bytes(8, "little")

    try:
        with control.Control().connect(f) as peer:
            peer.call("session.attach", session_id=f.sid)
            ticket = peer.call("data.connect", **selector, data_ref_id="terminal", subprotocol=protocol)
            if not ticket or not ticket.get("ticket"):
                raise ValueError("No terminal data ticket")
            with contextlib.ExitStack() as stack:
                token = base64.urlsafe_b64decode(ticket["ticket"] + "==")
                ws, reconnect = open_stream(stack, b"\x01" + token, "HELLO")
                write(peer, first)
                offset = len(read_until(ws, first))
            time.sleep(.1)
            write(peer, second)
            with contextlib.ExitStack() as stack:
                ws, next_token = open_stream(stack, resume(reconnect, offset), f"RESUME at {offset}")
                backlog = read_until(ws, second)
                consumed = len(second) // 2
            time.sleep(.1)
            write(peer, final)
            with contextlib.ExitStack() as stack:
                ws, _ = open_stream(stack, resume(next_token, offset + consumed), f"RESUME at {offset + consumed}")
                recovered = read_until(ws, final)
            expected = backlog[consumed:] + final + b"\r\n" + final + b"\r\n"
            valid = backlog == (second + b"\r\n") * 2 and recovered == expected
            f.calls.append(dict(args=["compare resumed terminal output"], exit=0 if valid else 1,
                                stdout=recovered.hex(), stderr="" if valid else f"Expected {expected.hex()}"))
    except (AssertionError, OSError, EOFError, ValueError) as error:
        f.calls.append(dict(args=["terminal catch-up"], exit=1, stdout="", stderr=str(error)))
    return dict(status="pass" if valid else "fail", calls=f.calls,
                detail="Reconnects a private terminal stream, consumes only part of the first catch-up "
                       "payload, disconnects again and resumes at the partial offset with the new token. "
                       "Requires the exact unread suffix and new output. Lost replies were not tested.")


def bootstrap_destroy_probe(f):
    f.calls = []
    samples = 0
    valid = True
    for i in range(6):
        made = f.parse(f.api("session.create", label=f"queue-disappearing-{i}",
                            initial_windows=[{"layout": fixture_layout()}])) or {}
        doomed = made.get("session_id")
        if not doomed:
            break
        with control.Control().connect(f) as client, control.Control().connect(f) as remover:
            if remover.call("session.attach", session_id=doomed) is None:
                break
            gate = threading.Barrier(2)

            def destroy():
                gate.wait(timeout=2)
                return remover.call("session.destroy", session_id=doomed)

            with ThreadPoolExecutor(max_workers=1) as pool:
                closure = pool.submit(destroy)
                gate.wait(timeout=2)
                try:
                    r = client.call("session.bootstrap", event_scope="session",
                                    attach_session_ids=[doomed, f.sid]) or {}
                    remaining = client.call("session.view", session_id=f.sid) or {}
                except (OSError, EOFError, ValueError) as error:
                    f.calls.append(dict(args=["control", "session.bootstrap"], exit=1, stdout="", stderr=str(error)))
                    r, remaining = {}, {}
                destroyed = closure.result(timeout=3)
            listed = f.parse(f.api("session.list")) or {}
            ids = {item.get("session_id") for item in listed.get("sessions", [])}
            attached = {item.get("session", {}).get("session_id") for item in r.get("attached_sessions") or []}
            if destroyed is not None and f.sid in ids and doomed not in ids and doomed not in attached:
                samples += 1
            valid &= (destroyed is not None and f.sid in attached and remaining.get("session_id") == f.sid
                      and f.sid in ids and doomed not in ids)
    return dict(status="fail" if not valid else "pass" if samples else "untested", calls=f.calls,
                detail=f"Starts bootstrap and session destruction together on separate private clients; "
                       f"{samples} samples omitted the destroyed session in bootstrap. Every completed "
                       "sample must still attach the surviving session and read its view on the same "
                       "connection. The exact server-side interleaving is not instrumented.")


def bootstrap_terminal_ticket_probe(f):
    f.calls = []
    protocol = "rex.data.terminal.v1"
    source = {"creator_name": "com.superlogical.terminal", "data_ref_id": "terminal",
              "subprotocol": protocol}
    valid = False
    with control.Control().connect(f) as peer:
        boot = peer.call("session.bootstrap", event_scope="session", attach_session_ids=[f.sid],
                         data_tickets=[source]) or {}
        ticket = next((item for item in boot.get("data_tickets") or []
                       if item.get("session_id") == f.sid and item.get("block_id") == f.block
                       and item.get("data_ref_id") == "terminal" and item.get("subprotocol") == protocol
                       and item.get("expires_in_ms", 0) > 0 and item.get("ticket")), None)
        if ticket:
            command = ["ws /api/data", protocol, "HELLO with ticket from session.bootstrap"]
            try:
                with contextlib.ExitStack() as stack:
                    ws = data_wire.WS(f.sock, "/api/data", protocol, stack)
                    token = base64.urlsafe_b64decode(ticket["ticket"] + "==")
                    ws.send(2, b"\x01" + token)
                    kind, body = ws.recv()
                    valid = len(token) == 16 and kind == 2 and len(body) == 32 and body[0] == 0x81
                    f.calls.append(dict(args=command, exit=0 if valid else 1,
                                        stdout=f"opcode={kind} length={len(body)} type={body[:1].hex()}", stderr=""))
            except (AssertionError, OSError, EOFError, ValueError) as error:
                f.calls.append(dict(args=command, exit=1, stdout="", stderr=str(error)))
    return dict(status="pass" if valid else "fail", calls=f.calls,
                detail="A new control connection requests a terminal ticket in session.bootstrap and "
                       "opens that exact block's data channel with it, without a data.connect request. "
                       "No latency comparison was made.")


def slow_control_request_probe(f):
    f.calls = []
    script = "".join("-- %06d %s\n" % (i, "x" * 50) for i in range(2048))
    script += 'rex.bind("ctrl+g",function() return true end)'
    args = {"scripts": [{"name": "queue-slow.lua", "source": script}]}
    delivered = False
    result = None
    with control.Control().connect(f) as peer:
        if peer.call("session.attach", session_id=f.sid) is None:
            return dict(status="untested", calls=f.calls, detail="Could not attach the private control client.")
        request = {"type": "request", "id": "queue-slow", "method": "client.set_script", "payload": args}
        size = len(json.dumps(request).encode())
        start = time.monotonic()
        summary = {"wire_payload_bytes": size, "chunk_bytes": 2048, "interval_seconds": .05,
                   "source_sha256": hashlib.sha256(script.encode()).hexdigest()}
        try:
            peer.send(request, chunk_size=2048, interval=.05)
            delivered = peer.receive("queue-slow", "client.set_script", summary) is not None
            if delivered:
                result = peer.call("client.key", session_id=f.sid, block_id=f.block,
                                   key={"key": "key_g", "mods": "ctrl", "unshifted_codepoint": 103,
                                        "action": "press"})
        except (OSError, EOFError, ValueError) as error:
            f.calls.append(dict(args=["control", "client.set_script", summary], exit=1, stdout="", stderr=str(error)))
        elapsed = time.monotonic() - start
    valid = size > 65536 and elapsed > 2 and delivered and (result or {}).get("handled") is True
    return dict(status="pass" if valid else "fail", calls=f.calls,
                detail=f"Sent a {size}-byte script request over the private control socket in 2 KiB "
                       f"chunks spaced 50 ms apart ({elapsed:.2f}s including response). Requires the same "
                       "connection to acknowledge the request and handle Ctrl+G using the final binding.")


def upload_disk_reserve_probe(f):
    f.calls = []
    floor = 2**31
    space = os.statvfs(f.path)
    free = space.f_bavail * space.f_frsize
    limit = 100 * 1024**2
    size = max(1, free - floor + 8 * 1024**2)
    f.calls.append(dict(args=["statvfs", str(f.path)], exit=0, stdout=str(free), stderr=""))
    if size > limit:
        return dict(status="untested", calls=f.calls,
                    detail="Too much free space to reach the reserve with one small reservation; no disk filler was written.")
    with control.Control().connect(f) as peer:
        attached = peer.call("session.attach", session_id=f.sid)
        if attached is None:
            return dict(status="untested", calls=f.calls, detail="Could not attach the private upload client.")
        response = peer.call("com.superlogical.terminal.upload_begin", session_id=f.sid, block_id=f.block,
                             args={"ref": "upload:" + str(uuid4()), "name": "queue-reserve", "size": size})
    valid = response is None and f.calls[-1]["exit"] == 1 and "conflict" in f.calls[-1]["stderr"] and (
        "uploads must leave " + str(floor)) in f.calls[-1]["stderr"]
    return dict(status="pass" if valid else "fail", calls=f.calls,
                detail="Requires terminal upload reservation to reject a file that would leave less "
                       "than 2 GiB free. No upload bytes were sent; the per-terminal aggregate cap "
                       "and oldest-file eviction were not verified.")


def html_link_schemes_probe(f):
    f.calls = []
    urls = {
        "http": "http://127.0.0.1:1/queue",
        "https": "https://example.invalid/queue",
        "mailto": "mailto:queue@example.invalid",
        "file": "file:///nonexistent/queue",
        "custom": "queue-fixture://example.invalid/queue",
    }
    output = "".join(f"\x1b]8;;{url}\x1b\\queue-link-{name}\x1b]8;;\x1b\\\n"
                     for name, url in urls.items())
    created = f.parse(f.call("run", "-s", f.sid, "--json", "--keep-open", "--shell=none",
                             "--", "/usr/bin/printf", "%s", output)) or {}
    block = next(iter(created.get("block_ids", [])), None)
    captured = ""
    ready = False
    if block:
        try:
            for _ in range(10):
                result = f.call("capture", "-b", block, "--format", "html", "--trim")
                captured = result["stdout"]
                ready = result["exit"] == 0 and all(f"queue-link-{name}" in captured for name in urls)
                if ready:
                    break
                time.sleep(.1)
        finally:
            f.api("block.close", session_id=f.sid, block_id=block)
    targets = set(re.findall(r'href="([^"]*)"', captured))
    valid = ready and targets - {"#"} == {url for name, url in urls.items() if name != "custom"}
    return dict(status="pass" if valid else "differs-from-docs" if ready else "untested", calls=f.calls,
                detail="Captures five labeled OSC 8 links as HTML without opening them. Requires exact "
                       "href values for HTTP, HTTPS, mailto and file, and no retained custom-scheme target. "
                       "A neutral # replacement is allowed.")


def kitty_file_error_probe(f):
    f.calls = []
    missing = f.path / "missing-graphics-file"
    encoded = base64.b64encode(os.fsencode(missing)).decode()
    code = """
import os, select, sys, tty
tty.setraw(0)
os.write(1, b"\\x1b_Ga=t,t=f,f=100,i=42001;" + sys.argv[1].encode() + b"\\x1b\\\\")
reply = b""
while not reply.endswith(b"\\x1b\\\\"):
    if not select.select([0], [], [], 1)[0]:
        break
    reply += os.read(0, 4096)
os.write(1, b"\\r\\nqueue-kitty-reply " + repr(reply).encode() + b"\\r\\n")
"""
    created = f.parse(f.call("run", "-s", f.sid, "--shell=none", "--keep-open", "--json",
                             "--", sys.executable, "-c", code, encoded)) or {}
    block = next(iter(created.get("block_ids", [])), None)
    reply = ""
    if block:
        try:
            for _ in range(20):
                captured = f.call("capture", "-b", block, "--trim")
                reply = next((line for line in captured["stdout"].splitlines()
                              if line.startswith("queue-kitty-reply ")), "")
                if reply:
                    break
                time.sleep(.1)
        finally:
            f.api("block.close", session_id=f.sid, block_id=block)
    valid = "i=42001" in reply and ("EINVAL: invalid data" in reply or "ENOENT" in reply
                                   or "no such file" in reply.lower())
    return dict(status="pass" if valid else "differs-from-docs" if reply else "untested", calls=f.calls,
                detail="Requests a Kitty graphics image from a missing private PNG and checks the "
                       "response for the exact image ID and a file-specific error, including the "
                       "changelog's example EINVAL: invalid data, rather than unsupported medium. "
                       "Shared-memory source and performance were not tested.")


def resume_job_probe(f):
    with tempfile.TemporaryDirectory(prefix="q", dir=f.path.parent) as path:
        child = Fixture(f.binary, Path(path), f.trace.with_name("resume-job.log"))
        child.config.write_text('rex.set("resume.trust.queue", {command={"/bin/sleep","9"}, detect=true})\n')

        def foreground(block, executable):
            for _ in range(20):
                result = child.call("block", "call", "-b", block, "process")
                process = (child.parse(result) or {}).get("foreground") or {}
                if process.get("path") == executable:
                    return process.get("pid")
                time.sleep(.1)
            return None

        with child.server("--restore=true", setup=False):
            result = child.call("new", "queue-resume-job", "--json")
            session = child.parse(result) or {}
            block = next((b for w in session.get("initial_windows", []) for b in w["block_ids"]), None)
            shell = next((shell for shell in ("/bin/zsh", "/bin/bash") if block and foreground(block, shell)), None)
            original = None
            if shell and child.call("send", "-b", block, "/bin/sleep 9\n")["exit"] == 0:
                original = foreground(block, "/bin/sleep")
                time.sleep(.5)
        restored = suspended = resumed = None
        if original:
            with child.server("--restore=true", setup=False):
                restored = foreground(block, "/bin/sleep")
                if restored and restored != original:
                    child.call("send-key", "-b", block, "ctrl+z")
                    suspended = foreground(block, shell)
                    if suspended and child.call("send", "-b", block, "fg\n")["exit"] == 0:
                        resumed = foreground(block, "/bin/sleep")
                    child.call("capture", "-b", block, "--trim")
        valid = bool(restored and restored != original and suspended and resumed == restored)
        return dict(status="pass" if valid else "differs-from-docs" if restored and restored != original else "untested",
                    calls=child.calls,
                    detail=f"Restarts a disposable foreground /bin/sleep, sends Ctrl+Z, and requires fg to "
                           f"return the same restored PID to the foreground. Default shell: {shell}; "
                           f"restored PID: {restored}; shell PID after Ctrl+Z: {suspended}; PID after fg: {resumed}. "
                           "Other shells and prompt status rendering were not exercised.")


def prompt_hook_probe(f):
    with tempfile.TemporaryDirectory(prefix="q", dir=f.path.parent) as path:
        child = Fixture(f.binary, Path(path), f.trace.with_name("prompt-hook.log"))
        home = child.path / "home"
        marker = child.path / "hook-runs"
        script = child.path / "queue-hook-program"
        script.write_text('#!/bin/sh\nprintf "%s\\n" "${QUEUE_HOOK-unset}" >> ' + shlex.quote(str(marker))
                          + '\nexec /bin/sleep 15\n')
        script.chmod(0o700)
        child.config.write_text('rex.set("resume.trust.queue", {command={"/bin/sleep","15"}, run={'
                                + json.dumps(str(script)) + '}, detect=true})\n')

        def configure(value):
            (home / ".zshrc").write_text(
                f'queue_precmd() {{ export QUEUE_HOOK={value}; }}\nprecmd_functions+=(queue_precmd)\n')

        def values():
            return marker.read_text().splitlines() if marker.is_file() else []

        def wait_count(count):
            for _ in range(20):
                if len(values()) >= count:
                    return
                time.sleep(.1)

        configure("first-prompt")
        arg = f"ZDOTDIR={home}"
        with child.server("--restore=true", setup=False):
            created = child.parse(child.call("new", "queue-hook", "--json", "--env", arg)) or {}
            block = next((b for w in created.get("initial_windows", []) for b in w["block_ids"]), None)
            if block:
                child.call("send", "-b", block, str(script) + "\n")
                wait_count(1)
                child.call("block", "call", "-b", block, "process")
                time.sleep(.5)
        started = values() == ["first-prompt"]
        configure("second-prompt")
        interactive = None
        if started:
            with child.server("--restore=true", setup=False):
                wait_count(2)
                child.call("block", "call", "-b", block, "process")
                restart_values = values()
                made = child.parse(child.call("run", "-s", created["session_id"], "--shell=/bin/zsh",
                                             "--keep-open", "--interactive", "--env", arg, "--json", "--",
                                             "/bin/sh", "-c", 'printf "%s\\n" "${QUEUE_HOOK-unset}"')) or {}
                bid = next(iter(made.get("block_ids", [])), None)
                if bid:
                    for _ in range(10):
                        result = child.call("capture", "-b", bid, "--trim")
                        if result["exit"] == 0 and "second-prompt" in result["stdout"].splitlines():
                            interactive = True
                            break
                        time.sleep(.1)
        else:
            restart_values = values()
        child.calls.append(dict(args=["read", str(marker)], exit=0 if marker.is_file() else 1,
                                stdout="\n".join(restart_values), stderr=""))
        restored = restart_values == ["first-prompt", "second-prompt"]
        return dict(status="pass" if restored and interactive else "differs-from-docs" if started else "untested",
                    calls=child.calls,
                    detail=f"Checks an environment marker assigned only by the private zsh precmd hook. "
                           f"Detected program read the new marker after restart: {restored}. "
                           f"rex run --interactive read it: {bool(interactive)}. Other shells were not tested.")


def resume_startup_interrupt_probe(f):
    with tempfile.TemporaryDirectory(prefix="q", dir=f.path.parent) as path:
        child = Fixture(f.binary, Path(path), f.trace.with_name("resume-startup-interrupt.log"))
        home = child.path / "home"
        entered = child.path / "startup-entered"
        finished = child.path / "startup-finished"
        child.config.write_text('rex.set("resume.trust.queue", {command={"/bin/sleep","20"}, detect=true})\n')
        with child.server("--restore=true", setup=False):
            created = child.parse(child.call("new", "queue-startup-interrupt", "--json",
                                             "--env", f"ZDOTDIR={home}")) or {}
            block = next((b for w in created.get("initial_windows", []) for b in w["block_ids"]), None)
            started = False
            if block and child.call("send", "-b", block, "/bin/sleep 20\n")["exit"] == 0:
                for _ in range(20):
                    process = child.parse(child.call("block", "call", "-b", block, "process")) or {}
                    if (process.get("foreground") or {}).get("path") == "/bin/sleep":
                        started = True
                        time.sleep(.5)
                        break
                    time.sleep(.1)
        (home / ".zshrc").write_text(f': > {shlex.quote(str(entered))}\n'
                                     '/bin/sleep 4\n'
                                     f': > {shlex.quote(str(finished))}\n')
        interrupted = alive = False
        if started:
            with child.server("--restore=true", setup=False):
                for _ in range(30):
                    if entered.is_file():
                        break
                    time.sleep(.1)
                if entered.is_file() and not finished.is_file():
                    child.calls.append(dict(args=["test", "-f", str(entered)], exit=0, stdout="", stderr=""))
                    interrupted = child.call("send-key", "-b", block, "ctrl+c")["exit"] == 0
                    for _ in range(20):
                        response = child.call("capture", "-b", block, "--trim")
                        if response["exit"] == 0 and "^C" in response["stdout"]:
                            child.call("send-key", "-b", block, "ctrl+c")
                            command = "printf 'queue-%s\\n' startup-alive\n"
                            if child.call("send", "-b", block, command)["exit"] != 0:
                                break
                            for _ in range(20):
                                captured = child.call("capture", "-b", block, "--trim")
                                if captured["exit"] == 0 and "queue-startup-alive" in captured["stdout"].splitlines():
                                    alive = True
                                    break
                                time.sleep(.15)
                            break
                        time.sleep(.1)
        return dict(status="pass" if interrupted and alive else "fail" if interrupted else "untested",
                    calls=child.calls,
                    detail="Sends Ctrl+C during a private zsh startup script on restart and requires a new "
                           "command to print its output in the same pane. Bash was not tested.")


def forward_takeover_probe(f):
    f.calls = []
    bound = f.path / "takeover-listener"
    target = f.path / "takeover-target"
    args = ["forward", "new", "-s", f.sid, "-R", f"{bound}:{target}"]

    def wait_state(state, timeout):
        deadline = time.monotonic() + timeout
        while time.monotonic() < deadline:
            result = f.call("forward", "ls", "-s", f.sid, "--json")
            forwards = (f.parse(result) or {}).get("forwards") or []
            if len(forwards) == 1 and forwards[0].get("state") == state:
                return forwards[0].get("block_id"), result["stderr"]
            time.sleep(.2)
        return None, ""

    def launch():
        return subprocess.Popen(f.argv(*args), cwd=f.path, env=f.env, stdout=subprocess.PIPE,
                                stderr=subprocess.PIPE, text=True)

    def finish(proc, abrupt):
        if proc.poll() is None:
            proc.kill() if abrupt else proc.terminate()
        stdout, stderr = proc.communicate(timeout=3)
        f.calls.append(dict(args=args, exit=proc.returncode, stdout=stdout, stderr=stderr))

    first_id = replacement_id = disconnected_id = None
    relayed = False
    with socket.socket(socket.AF_UNIX) as listener:
        listener.bind(str(target))
        listener.listen()
        listener.settimeout(2)
        first = launch()
        try:
            first_id, _ = wait_state("active", 3)
        finally:
            finish(first, abrupt=True)
        if first_id:
            disconnected_id, _ = wait_state("away", 2)
            second = launch()
            try:
                replacement_id, _ = wait_state("active", 3)
                if replacement_id and bound.is_socket():
                    with socket.socket(socket.AF_UNIX) as connection:
                        connection.settimeout(2)
                        connection.connect(str(bound))
                        connection.sendall(b"queue-takeover")
                        with listener.accept()[0] as peer:
                            peer.settimeout(2)
                            received = peer.recv(64)
                        relayed = received == b"queue-takeover"
                        f.calls.append(dict(args=["read", str(target)], exit=0 if relayed else 1,
                                            stdout=received.decode(errors="replace"), stderr=""))
            except OSError as err:
                f.calls.append(dict(args=["relay", str(bound)], exit=1, stdout="", stderr=str(err)))
            finally:
                finish(second, abrupt=False)
                f.call("forward", "close", "-s", f.sid, "--all")
    valid = first_id and first_id == disconnected_id == replacement_id and relayed
    return dict(status="pass" if valid else "fail", calls=f.calls,
                detail="Kills the only private -R owner, observes its record go away, then reruns the identical command. "
                       "Requires the same block ID, the same listening socket, and exact relay bytes. "
                       "A long-lived orphan and the open and share wrappers were not tested.")


def python_resume_fixture(f):
    with tempfile.TemporaryDirectory(prefix="q", dir=f.path.parent) as path:
        child = Fixture(f.binary, Path(path), f.trace.with_name("resume-python.log"))
        script = child.path / "queue-python"
        runs = child.path / "python-runs"
        script.write_text(f"""#!{sys.executable} -I
import base64, hashlib, os, sys, time
from pathlib import Path
with Path({str(runs)!r}).open("a") as f:
    print(os.getpid(), sys.flags.isolated, file=f)
token = os.environ.pop("OSC7577_TOKEN", "")
if token:
    argv = base64.b64encode(os.fsencode(__file__)).decode()
    body = f"pid={{os.getpid()}}:time={{int(time.time())}}:argv={{argv}}"
    mac = hashlib.sha256(f"{{body}}:{{token}}".encode()).hexdigest()
    print(f"\033]7577;{{body}}:mac={{mac}}\033\\\\", end="", flush=True)
time.sleep(20)
""")
        script.chmod(0o700)
        child.config.write_text('rex.set("resume.trust.queue", {command={'
                                + json.dumps(str(script)) + '}})\n')

        def read_runs(count):
            for _ in range(20):
                lines = runs.read_text().splitlines() if runs.is_file() else []
                if len(lines) >= count:
                    break
                time.sleep(.1)
            child.calls.append(dict(args=["read", str(runs)], exit=0 if runs.is_file() else 1,
                                    stdout="\n".join(lines), stderr=""))
            return lines

        record = False
        started = []
        restored = []
        with child.server("--restore=true", setup=False):
            created = child.parse(child.call("new", "queue-python", "--json")) or {}
            block = next((b for w in created.get("initial_windows", []) for b in w["block_ids"]), None)
            if block and child.call("send", "-b", block, shlex.quote(str(script)) + "\n")["exit"] == 0:
                started = read_runs(1)
                if started and started[0].endswith(" 1"):
                    for _ in range(15):
                        records = child.parse(child.api("com.superlogical.terminal.program_resume_records",
                                                        session_id=created["session_id"], block_id=block, args={})) or {}
                        record = any(str(script) in (r.get("command") or r.get("reported_command") or [])
                                     for r in records.get("records", []))
                        if record:
                            break
                        time.sleep(.1)
        if started and started[0].endswith(" 1"):
            with child.server("--restore=true", setup=False):
                restored = read_runs(2)
                child.call("block", "call", "-b", block, "process")
        valid = record and len(restored) == 2 and restored[0] != restored[1] and restored[1].endswith(" 1")
        return dict(status="pass" if valid else "differs-from-docs" if started else "untested",
                    calls=child.calls, detail="Runs a private cooperating Python script via a shebang with -I "
                    "before the script name, verifies its Program Resume record, and requires a different "
                    "process with Python isolated mode still set after a private restart. Hermes was not tested.")


def resume_records_fixture(f):
    with tempfile.TemporaryDirectory(prefix="q", dir=f.path.parent) as path:
        child = Fixture(f.binary, Path(path), f.trace.with_name("resume-records.log"))
        with child.server("--restore=true"):
            return resume_records_probe(child)


def resume_records_probe(f):
    f.calls = []
    marker = f.path / "resume-record-ready"
    trigger = f.path / "resume-record-go"
    script = f.path / "resume-record.sh"
    script.write_text(r"""
if [ -n "$OSC7577_TOKEN" ]; then printf 'token-present %s\n' "$$" > "$1"
else printf 'token-missing %s\n' "$$" > "$1"; fi
while [ ! -f "$2" ]; do sleep .05; done
argv=$(printf %s /bin/cat | base64 | tr -d '\n')
body=$(printf 'pid=%s:time=%s:argv=%s' "$$" "$(date +%s)" "$argv")
mac=$(printf '%s:%s' "$body" "$OSC7577_TOKEN" | shasum -a 256 | cut -c1-64)
printf '\033]7577;%s:mac=%s\033\\' "$body" "$mac"
unset OSC7577_TOKEN
exec /bin/cat
""")
    valid = False
    with control.Control().connect(f) as observer:
        observer.call("session.attach", session_id=f.sid)
        layout = {"block": {"flavor": "com.superlogical.terminal.shell"}}
        window = observer.call("session.new_window", session_id=f.sid, layout=layout) or {}
        block = next(iter(window.get("block_ids", [])), None)
        if block:
            try:
                f.call("send", "-b", block, f"exec /bin/sh {script} {marker} {trigger}\n")
                ready = wait_for_value(lambda: marker.read_text().strip() if marker.exists() else "",
                                       bool, f.request_timeout)
                f.calls.append(dict(args=["read", str(marker)], exit=0 if ready else 1, stdout=ready, stderr=""))
                method = "com.superlogical.terminal.program_resume_records"
                before = observer.call(method, session_id=f.sid, block_id=block, args={})
                trigger.touch()

                def matches(records):
                    return any((r.get("reported_command") or r.get("command")) == ["/bin/cat"]
                               for r in records)

                event = observer.await_event("block_event", lambda item:
                                             item.get("name") == "program_resume_changed"
                                             and item.get("block_id") == block, timeout=f.request_timeout)
                if not event:
                    f.calls.append(dict(args=["control-event", "program_resume_changed"], exit=1,
                                        stdout="", stderr="No matching event before deadline"))
                after = f.parse(f.api(method, session_id=f.sid, block_id=block, args={})) or {}
                valid = ready.startswith("token-present ") and before == {"records": []} and event and matches(after.get("records", []))
            finally:
                f.api("session.close_window", session_id=f.sid, window_id=window["window_id"])
    return dict(status="pass" if valid else "fail" if block and ready.startswith("token-present ") else "untested", calls=f.calls,
                detail="Reads an empty record list before allowing a fixture process to send its own OSC 7577 "
                       "report. Requires a change event from the exact block and /bin/cat in the readback. "
                       "The process records only whether its disposable token was present.")


def shell_command_name_probe(f):
    f.calls = []
    bin_dir = f.path / "dash-command"
    bin_dir.mkdir()
    command = bin_dir / "-c"
    command.write_text('#!/bin/sh\nprintf "queue-dash-command:%s\\n" "$1"\n')
    command.chmod(0o700)
    shells = [s for s in ("/bin/bash", "/bin/sh", "/bin/dash", "/bin/ksh", "/usr/local/bin/fish",
                           "/opt/homebrew/bin/fish") if os.access(s, os.X_OK)]
    checked = []
    for shell in shells:
        result = f.call("run", "-s", f.sid, "--shell", shell, "--env", f"PATH={bin_dir}:{f.env['PATH']}",
                        "--json", "--keep-open", "--", "-c", "queue-argument")
        block = next(iter((f.parse(result) or {}).get("block_ids", [])), None)
        seen = False
        if block:
            try:
                for _ in range(10):
                    readback = f.call("capture", "-b", block, "--trim")
                    if readback["exit"] == 0 and "queue-dash-command:queue-argument" in readback["stdout"].splitlines():
                        seen = True
                        break
                    time.sleep(.05)
            finally:
                f.api("block.close", session_id=f.sid, block_id=block)
        checked.append(seen)
    return dict(status="pass" if checked and all(checked) else "fail", calls=f.calls,
                detail=f"Runs an actual executable named -c, with one argument, via each available named shell. "
                       f"Checks exact output: {dict(zip(shells, checked))}. Other shells were not exercised.")


def tailscale_environment_probe(f):
    f.calls = []
    def call(endpoint, *args):
        command = [str(f.binary), "--autostart=false", "--timeout", "750ms", *args, "--json"]
        result = subprocess.run(command, cwd=f.path, env={**f.env, "REX_SERVER": endpoint},
                                capture_output=True, text=True, timeout=4)
        entry = dict(args=["REX_SERVER=" + endpoint, *command[1:]], exit=result.returncode,
                     stdout=result.stdout, stderr=result.stderr)
        f.calls.append(entry)
        return entry

    status = f.parse(call(f.endpoint, "server", "status")) or {}
    off = f.parse(call(f.endpoint, "server", "tailscale", "off")) or {}
    missing = "unix://" + str(f.path / "no-server")
    wrong_status = call(missing, "server", "status")
    wrong_off = call(missing, "server", "tailscale", "off")
    valid = (status.get("endpoint") == f.endpoint and off.get("state") == "disabled"
             and all(r["exit"] != 0 and str(f.path / "no-server") in r["stderr"]
                     for r in (wrong_status, wrong_off)))
    return dict(status="pass" if valid else "fail", calls=f.calls,
                detail="No -S flag: REX_SERVER routes status and idempotent tailscale off to the private listener. "
                       "Both reject a second, missing explicit endpoint. Shared-server and pairing hints are not tested.")


def lua_layout_action_probe(f):
    f.calls = []
    code = """
      local function pane()
        return rex.layout.block{flavor="com.superlogical.terminal.shell",options={command={"/bin/cat"}}}
      end
      rex.action{name="queue_split",title="Queue split",run=function()
        local result, err=rex.session.new_window{
          window_label="queue-lua-layout",layout=rex.layout.horizontal(.4,pane(),pane())}
        assert(result,tostring(err))
        assert(#result.block_ids==2 and result.block_ids[1]~=result.block_ids[2])
        return result.window_id
      end}
      rex.on("window_created",function(_, ev)
        if ev.label=="queue-lua-layout" then
          print("queue-event",ev.window_id)
          rex.stop(0)
        end
      end)
      local id, err=rex.invoke("queue_split",{})
      assert(id,tostring(err))
      print("queue-action",id)
    """
    result = f.call("do", "-s", f.sid, "-e", code)
    action = re.search(r"(?m)^queue-action\t(window:[^\s]+)$", result["stdout"])
    event = re.search(r"(?m)^queue-event\t(window:[^\s]+)$", result["stdout"])
    view = f.parse(f.api("session.view", session_id=f.sid)) or {}
    valid = (result["exit"] == 0 and action and event and action[1] == event[1]
             and any(window.get("window_id") == action[1] for window in view.get("windows", [])))
    if action:
        f.api("session.close_window", session_id=f.sid, window_id=action[1])
    return dict(status="pass" if valid else "fail", calls=f.calls,
                detail="On later Stable, rex do registers and invokes an action that creates a two-pane layout. "
                       "The action, subscribed event, and session view must report the same window ID.")


def lost_client_probe(f):
    f.calls = []
    with control.Control().connect(f) as observer:
        observer.call("session.attach", session_id=f.sid)
        with control.Control().connect(f) as target:
            attached = target.call("session.attach", session_id=f.sid)
            before = (observer.call("client.inspect", client_id=target.client_id) or {}).get("client", {})
        notified = observer.await_event("client_connection_changed", lambda item:
                                        item.get("client_id") == target.client_id
                                        and item.get("connection_state") == "lost")
        after = (observer.call("client.inspect", client_id=target.client_id) or {}).get("client", {})
    valid = (attached is not None and bool(before) and before.get("connection_state") != "lost"
             and notified and after.get("connection_state") == "lost")
    return dict(status="pass" if valid else "fail", calls=f.calls,
                detail="On later Stable, an attached target remains inspectable under its exact client ID "
                       "after its socket closes, and the API reports lost both in the event and inspection. "
                       "Reconnection itself was not exercised.")


def lua_suspended_handler_probe(f):
    f.calls = []
    marker = f.path / "lua-handler-ran"
    action = "queue.suspend"
    code = """
      local marker=""" + json.dumps(str(marker)) + """
      rex.after(.4,function()
        assert(rex.exec({"/usr/bin/touch",marker}))
      end)
      rex.after(.05,function()
        local r,err=rex.call("client.perform",{client_id=CLIENT_ID,action="queue.suspend",timeout_ms=1500})
        assert(r,tostring(err))
        print("queue-client-replied")
      end)
    """
    with control.Control().connect(f) as peer:
        name = "queue-suspended-client"
        if peer.call("client.set_label", label=name) is None:
            return dict(status="untested", calls=f.calls, detail="Could not name the private client.")
        argv = ["-C", name, "do", "-e", code.replace("CLIENT_ID", json.dumps(peer.client_id))]
        event = {}

        def match(item):
            if item.get("action") == action:
                event.update(item)
                return True
            return False

        with subprocess.Popen(f.argv(*argv), cwd=f.path, env=f.env, stdout=subprocess.PIPE,
                              stderr=subprocess.PIPE, text=True) as proc:
            delivered = peer.await_event("client_perform_requested", match)
            before_reply = False
            if delivered:
                for _ in range(30):
                    if marker.is_file() and proc.poll() is None:
                        before_reply = True
                        break
                    time.sleep(.025)
                f.calls.append(dict(args=["test", "-f", str(marker)], exit=0 if before_reply else 1,
                                    stdout="", stderr=""))
                peer.call("client.reply", call_id=event["call_id"], result={})
            try:
                stdout, stderr = proc.communicate(timeout=3)
            except subprocess.TimeoutExpired:
                proc.kill()
                stdout, stderr = proc.communicate()
            f.calls.append(dict(args=argv, exit=proc.returncode, stdout=stdout, stderr=stderr))
    valid = delivered and before_reply and proc.returncode == 0 and "queue-client-replied" in stdout.splitlines()
    return dict(status="pass" if valid else "fail" if delivered else "untested", calls=f.calls,
                detail="While a Lua client.perform blocks on a disposable control peer, a Lua timer handler "
                       "must create a private marker. Only then does the peer reply and the original call finish. "
                       "Server-API blocking was not covered.")


def client_disconnect_probe(f):
    f.calls = []
    action = "queue.test"
    argv = ["-C", "queue-disconnecting-client", "do", action]
    with control.Control().connect(f) as peer:
        named = peer.call("client.set_label", label=argv[1])
        if named is None:
            return dict(status="untested", calls=f.calls,
                        detail="The private target client could not be named.")
        peer.sock.settimeout(2)
        started = time.monotonic()
        proc = subprocess.Popen(f.argv(*argv), cwd=f.path, env=f.env,
                                stdout=subprocess.PIPE, stderr=subprocess.PIPE, text=True)
        delivered = peer.await_event("client_perform_requested", lambda item: item.get("action") == action)
    try:
        stdout, stderr = proc.communicate(timeout=3)
    except subprocess.TimeoutExpired:
        proc.kill()
        stdout, stderr = proc.communicate()
    elapsed = time.monotonic() - started
    f.calls.append(dict(args=argv, exit=proc.returncode, stdout=stdout, stderr=stderr,
                        elapsed=round(elapsed, 3)))
    valid = delivered and proc.returncode == 4 and elapsed < 2 and (
        "client_unavailable" in stderr or f'"{argv[1]}" lost its connection before it answered' in stderr)
    return dict(status="pass" if valid else "fail" if delivered else "untested", calls=f.calls,
                detail="Targets a named disposable client with rex do, waits for the exact action event, "
                       "then closes the control stream without replying. Checks for a prompt client-unavailable error.")


def resume_config_probe(f):
    f.calls = []
    config = f.path / "config" / "resume-warnings.lua"

    def check(code):
        config.write_text(code + "\n")
        result = f.call("config", "check", str(config), "--json")
        report = f.parse(result) or {}
        rule = next((entry["rule"] for entry in report.get("resume_rules", [])
                     if entry["name"] == "claude"), {})
        return result, rule

    patched, rule = check(
        'rex.set("resume.trust.claude.dir", "~/queue-restricted")\n'
        'rex.set("resume.trust.claude.dir", false)\n'
        'rex.set("resume.trust.claude.flags.--model", "drop")\n'
        'rex.set("resume.trust.claude.flags.--continue", "refuse")')
    kept, keep_rule = check('rex.set("resume.trust.claude.flags.--model", "keep")')
    typo, typo_rule = check('rex.set("resume.trust.claude.flgs", true)')
    replaced, replacement = check('rex.set("resume.trust.claude", {command={"claude"}})')
    flags = rule.get("flags", {})
    semantics = (patched["exit"] == kept["exit"] == typo["exit"] == replaced["exit"] == 0
                 and flags.get("--model") == {"1": "drop", "values": 1}
                 and keep_rule.get("flags", {}).get("--model") == {"1": "keep", "values": 1}
                 and "--continue" not in flags and "dir" not in rule
                 and not typo_rule and "did you mean" in typo["stdout"]
                 and replacement == {"command": ["claude"]})
    warning = any(d.get("severity") == "warning"
                  and "claude" in d.get("message", "").lower()
                  for d in (f.parse(replaced) or {}).get("diagnostics", []))
    status = "fail" if not semantics else "pass" if warning else "differs-from-docs"
    return dict(status=status, calls=f.calls, detail=(
        "Checks that keep/drop preserve --model arity, refuse removes --continue, dir=false "
        "clears the directory, a typo suggests flags, and replacing the whole rule emits a warning."
        + (" Whole-rule replacement emitted no warning." if semantics and not warning else "")))


def idle_http_probe(f):
    with tempfile.TemporaryDirectory(prefix="q", dir=f.path.parent) as path:
        child = Fixture(f.binary, Path(path), f.trace.with_name("release-idle-http.log"))
        with socket.socket() as reservation:
            reservation.bind(("127.0.0.1", 0))
            port = reservation.getsockname()[1]
        elapsed = None
        with child.server("--extra-listen", f"http://127.0.0.1:{port}", "--allow-anonymous", setup=False):
            connection = http.client.HTTPConnection("127.0.0.1", port, timeout=3)
            try:
                connection.request("GET", "/llms.txt")
                response = connection.getresponse()
                response.read()
                child.calls.append(dict(args=["GET", "/llms.txt"], exit=response.status,
                                        stdout="", stderr=""))
                if response.status == 200 and connection.sock is not None:
                    connection.sock.settimeout(135)
                    start = time.monotonic()
                    try:
                        if connection.sock.recv(1) == b"":
                            elapsed = time.monotonic() - start
                    except TimeoutError:
                        pass
            finally:
                connection.close()
            live = child.call("server", "status", "--json")
        child.calls.append(dict(args=["wait for idle HTTP EOF"], exit=0 if elapsed is not None else 1,
                                stdout=str(round(elapsed, 3)) if elapsed is not None else "", stderr=""))
        valid = live["exit"] == 0 and elapsed is not None and 115 <= elapsed <= 130
        return dict(status="pass" if valid else "fail", calls=child.calls,
                    detail="Reads /llms.txt completely over a private loopback HTTP connection, checks EOF after roughly 120 idle seconds, and verifies the server is still alive via its private Unix socket.")


def forward_release_probe(f):
    f.calls = []
    alias = f.call("fwd", "--help")
    valid_alias = alias["exit"] == 0 and "forward" in alias["stdout"]
    cases = (
        (forward_http_fixture, "forward open", "--session"),
        (forward_http_fixture, "forward share", "--session"),
        (forward_fixture, "forward new", "--local"),
        (forward_fixture, "forward new", "--remote"),
        (forward_fixture, "forward close", "--all"),
    )
    outcomes = [run(f, name, option) for run, name, option in cases]
    status = "pass" if valid_alias and all(result == "pass" for result, _ in outcomes) else "fail"
    scope = "; ".join(f"{name} {opt}: {result} ({detail})"
                      for (_, name, opt), (result, detail) in zip(cases, outcomes))
    return dict(status=status, calls=f.calls,
                detail=f"fwd help alias: {'pass' if valid_alias else 'fail'}. {scope} "
                       "Checks loopback HTTP and both directions over private Unix sockets; "
                       "automatic reconnect and orphan cleanup were not tested.")


def forward_block_probe(f):
    f.calls = []
    command = ("from http.server import BaseHTTPRequestHandler, HTTPServer\n"
               "class Handler(BaseHTTPRequestHandler):\n"
               " def do_GET(self):\n"
               "  self.send_response(200); self.end_headers(); self.wfile.write(b'queue-block-forward')\n"
               "servers=[HTTPServer(('127.0.0.1',0),Handler) for _ in range(int(__import__('sys').argv[1]))]\n"
               "print('queue-listeners=' + ','.join(str(x.server_port) for x in servers), flush=True)\n"
               "servers[0].serve_forever()\n")
    valid = []
    for count in (1, 2):
        window = f.parse(f.call("run", "-s", f.sid, "--json", "--shell=none", "--",
                                sys.executable, "-c", command, str(count))) or {}
        block = next(iter(window.get("block_ids", [])), None)
        matched = False
        if not block:
            valid.append(False)
            continue
        try:
            ports = set()
            for _ in range(20):
                capture = f.call("capture", "-b", block, "--trim")
                actual = re.search(r"(?m)^queue-listeners=([0-9,]+)$", capture["stdout"])
                if actual:
                    expected = {int(x) for x in actual[1].split(",")}
                    status = f.parse(f.call("block", "call", "-s", f.sid, "-b", block, "ports")) or {}
                    ports = {item["port"] for item in status.get("ports", []) if item.get("protocol") == "tcp"}
                    if len(expected) == count and expected <= ports:
                        break
                time.sleep(.1)
            else:
                continue
            args = ["forward", "open", "--session", f.sid, "--url-only", block]
            if count == 1:
                proc = subprocess.Popen(f.argv(*args), cwd=f.path, env=f.env,
                                        stdout=subprocess.PIPE, stderr=subprocess.PIPE, text=True)
                line = ""
                try:
                    if select.select([proc.stdout], [], [], 2)[0]:
                        line = proc.stdout.readline().strip()
                        url = urlsplit(line)
                        if url.scheme == "http" and url.hostname in {"127.0.0.1", "localhost"} and url.port:
                            connection = http.client.HTTPConnection(url.hostname, url.port, timeout=1)
                            try:
                                connection.request("GET", "/")
                                response = connection.getresponse()
                                body = response.read().decode()
                                matched = response.status == 200 and body == "queue-block-forward"
                                f.calls.append(dict(args=["GET", line], exit=0, stdout=body, stderr=""))
                            finally:
                                connection.close()
                except (OSError, ValueError, http.client.HTTPException):
                    pass
                finally:
                    if proc.poll() is None:
                        proc.terminate()
                    stdout, stderr = proc.communicate(timeout=3)
                    f.calls.append(dict(args=args, exit=proc.returncode, stdout=line + "\n" + stdout, stderr=stderr))
            else:
                result = f.call(*args)
                output = result["stdout"] + result["stderr"]
                matched = all(re.search(r"rex forward open \S*:" + str(port) + r"\b", output)
                              for port in expected)
        finally:
            f.api("block.close", session_id=f.sid, block_id=block)
            valid.append(matched)
    return dict(status="pass" if valid == [True, True] else "fail", calls=f.calls,
                detail="For one loopback listener, forwards by terminal block ID and checks the exact HTTP response; for two listeners, checks both exact ports appear as forward-open suggestions.")


def quick_restore_probe(f):
    with tempfile.TemporaryDirectory(prefix="q", dir=f.path.parent) as path:
        child = Fixture(f.binary, Path(path), f.trace.with_name("release-quick-restore.log"))
        cwd = child.path / "work"
        cwd.mkdir()
        with child.server("--restore=true", setup=False):
            created = child.parse(child.call("new", "queue-quick-restore", "--json", "--cwd", str(cwd))) or {}
            block = next((b for window in created.get("initial_windows", []) for b in window["block_ids"]), None)
        valid = False
        if block:
            with child.server("--restore=true", setup=False):
                pass
            with child.server("--restore=true", setup=False):
                sent = child.call("send", "-b", block, "/bin/pwd; echo queue-quick-restored\n")
                for _ in range(10):
                    captured = child.call("capture", "-b", block, "--trim")
                    lines = captured["stdout"].splitlines()
                    valid = sent["exit"] == captured["exit"] == 0 and any(
                        a == str(cwd.resolve()) and b == "queue-quick-restored" for a, b in zip(lines, lines[1:]))
                    if valid:
                        break
                    time.sleep(.05)
        return dict(status="pass" if valid else "fail", calls=child.calls,
                    detail="Stops a private foreground server immediately after creating a terminal with a fixture cwd, starts and stops it as soon as the listener appears, then checks the exact cwd in the restored block after the second restart.")


def detected_resume_probe(f):
    with tempfile.TemporaryDirectory(prefix="q", dir=f.path.parent) as path:
        child = Fixture(f.binary, Path(path), f.trace.with_name("release-detect-resume.log"))
        workspace = child.path / "cwd"
        workspace.mkdir()
        marker = workspace / "runs"
        program = child.path / "queue-resume"
        program.write_text('#!/bin/sh\n/bin/pwd >> runs\nexec /bin/cat\n')
        program.chmod(0o700)
        child.config.write_text(
            'rex.set("resume.trust.queue", {command = {"/bin/cat"}, run = {'
            + json.dumps(str(program)) + '}, detect = true})\n')
        with child.server("--restore=true", setup=False):
            checked = child.call("config", "check", str(child.config))
            created = child.parse(child.call("new", "queue-detected", "--json", "--cwd", str(workspace))) or {}
            block = next((b for window in created.get("initial_windows", []) for b in window["block_ids"]), None)
            started = False
            if block and checked["exit"] == 0:
                sent = child.call("send", "-b", block, f'{program}\n')
                for _ in range(15):
                    if marker.is_file() and marker.read_text().splitlines() == [str(workspace.resolve())]:
                        started = sent["exit"] == 0
                        break
                    time.sleep(.1)
                if started:
                    time.sleep(.5)
                    child.call("block", "call", "-b", block, "process")
        valid = False
        if started:
            with child.server("--restore=true", setup=False):
                for _ in range(20):
                    if marker.read_text().splitlines() == [str(workspace.resolve())] * 2:
                        valid = True
                        break
                    time.sleep(.1)
                child.call("block", "call", "-b", block, "process")
        child.calls.append(dict(args=["read", str(marker)], exit=0 if marker.is_file() else 1,
                                stdout=marker.read_text() if marker.is_file() else "", stderr=""))
        return dict(status="pass" if valid else "fail", calls=child.calls,
                    detail="Uses an explicit detect=true rule for a foreground cat that emits no protocol report. The replacement executable records pwd before and after private restart; both invocations must use the same fixture directory.")


def parallel_teardown_probe(f):
    calls = []
    valid = True
    for teardown in ("window", "session", "server"):
        with tempfile.TemporaryDirectory(prefix="q", dir=f.path.parent) as path:
            child = Fixture(f.binary, Path(path), f.trace.with_name(f"release-teardown-{teardown}.log"))
            with child.server() as proc:
                pid_files = []
                for index in range(4):
                    pid_file = child.path / f"ready-{index}"
                    command = "trap '' HUP TERM; printf '%s' \"$$\" > \"$1\"; exec /bin/sleep 12"
                    made = child.parse(child.call(
                        "split", "-s", child.sid, "-b", child.block, "--json", "--shell=none",
                        "--", "/bin/sh", "-c", command, "queue", str(pid_file))) or {}
                    if made.get("block_ids"):
                        pid_files.append(pid_file)
                deadline = time.monotonic() + 2
                while not all(path.is_file() for path in pid_files) and time.monotonic() < deadline:
                    time.sleep(.025)
                pids = [path.read_text().strip() for path in pid_files if path.is_file()]
                if len(pids) != 4 or len(set(pids)) != 4 or not all(pid.isdecimal() for pid in pids):
                    valid = False
                    calls.extend(child.calls)
                    continue
                started = time.monotonic()
                if teardown == "window":
                    result = child.api("session.close_window", session_id=child.sid, window_id=child.win)
                elif teardown == "session":
                    result = child.api("session.destroy", session_id=child.sid)
                else:
                    result = child.call("server", "stop", "--timeout", "5s")
                    if result["exit"] == 0:
                        proc.wait(timeout=5)
                argv = ["/bin/ps", "-o", "pid=", "-p", ",".join(pids)]
                while True:
                    check = subprocess.run(argv, cwd=child.path, env=child.env, capture_output=True, text=True, timeout=2)
                    elapsed = time.monotonic() - started
                    if not check.stdout.strip() or elapsed >= 3:
                        break
                    time.sleep(.025)
                child.calls.append(dict(args=argv, exit=check.returncode, stdout=check.stdout,
                                        stderr=check.stderr, elapsed=round(elapsed, 3)))
                valid &= result["exit"] == 0 and check.returncode == 1 and not check.stdout.strip() and elapsed < 2.5
                calls.extend(child.calls)
    return dict(status="pass" if valid else "fail", calls=calls,
                detail="For window close, session destroy and foreground server stop, starts four signal-resistant children and measures time until all exact PIDs disappear. Checks each is under 2.5 seconds rather than about four sequential one-second waits.")


def shell_restore_probe(f):
    with tempfile.TemporaryDirectory(prefix="q", dir=f.path.parent) as path:
        child = Fixture(f.binary, Path(path), f.trace.with_name("release-shell-restore.log"))
        missing = child.path / "bash"
        missing.symlink_to("/bin/bash")

        def foreground(block, expected=None):
            deadline = time.monotonic() + 2
            while True:
                result = child.call("block", "call", "-b", block, "process")
                status = child.parse(result) or {}
                active = status.get("foreground") or {}
                executable = active.get("path")
                if executable and (executable == expected or
                                   expected is None and active.get("argv0", "").startswith("-")):
                    return executable
                if status.get("last_exit") is not None or time.monotonic() >= deadline:
                    return None
                time.sleep(.1)

        blocks = []
        with child.server("--restore=true"):
            default = child.parse(child.call("window", "new", "-s", child.sid, "--json")) or {}
            default_block = next(iter(default.get("block_ids", [])), None)
            default_path = foreground(default_block) if default_block else None
            for executable in ("/bin/bash", str(missing)):
                made = child.parse(child.call(
                    "window", "new", "-s", child.sid, "--json", "--shell=" + executable,
                    "--", "/bin/bash", "--noprofile", "--norc")) or {}
                blocks.extend(made.get("block_ids", []))
            ready = (default_path is not None and default_path != "/bin/bash"
                     and len(blocks) == 2 and all(foreground(block, "/bin/bash") for block in blocks))
        missing.unlink()
        child.calls.append(dict(args=["unlink", str(missing)], exit=0, stdout="", stderr=""))
        retained = fallback = False
        if ready:
            with child.server("--restore=true", setup=False):
                retained = foreground(blocks[0], "/bin/bash") == "/bin/bash"
                fallback = foreground(blocks[1], default_path) == default_path
        return dict(status="pass" if retained and fallback else "differs-from-docs" if retained else "fail",
                    calls=child.calls,
                    detail="Checks the restored foreground executables for an explicit bash shell and a "
                           "bash symlink removed before restart. The latter should start the default shell. "
                           f"Retained: {retained}. Fell back: {fallback}.")


def tls_timeout_probe(f):
    f.calls = []
    answered = threading.Event()
    done = threading.Event()
    with socket.socket() as listener, socket.socket() as silent:
        listener.bind(("127.0.0.1", 0))
        listener.listen()
        listener.settimeout(3)
        silent.bind(("127.0.0.1", 0))

        def hold():
            try:
                with listener.accept()[0]:
                    answered.set()
                    done.wait(3)
            except TimeoutError:
                pass

        worker = threading.Thread(target=hold, daemon=True)
        worker.start()
        try:
            stalled = f.call("-S", f"https://127.0.0.1:{listener.getsockname()[1]}",
                             "--timeout", "750ms", "ls")
        finally:
            done.set()
            worker.join()
        missing = f.call("-S", f"https://127.0.0.1:{silent.getsockname()[1]}",
                          "--timeout", "750ms", "ls")
    reached = answered.is_set() and stalled["exit"] == missing["exit"] == 4
    valid = (reached and "tls handshake" in stalled["stderr"].lower()
             and "tls handshake" not in missing["stderr"].lower()
             and "refused" in missing["stderr"].lower())
    return dict(status="pass" if valid else "differs-from-docs" if reached else "untested", calls=f.calls,
                detail="Compares a private loopback socket that accepts TCP but never answers TLS with a "
                       "separate reserved non-listening port. Only the former should report a TLS handshake timeout.")


def stable_release_lifecycle(f):
    out = log_level_probes(f)
    out.update(crash_restore_probes(f))
    out["1.0.0/156"] = quick_restore_probe(f)
    out["1.0.0/53"] = detected_resume_probe(f)
    out["1.0.0/66"] = out["1.0.0/53"]
    out["1.0.0/72"] = final_event_probe(f)
    out["1.0.0/138"] = parallel_teardown_probe(f)
    out["1.0.0/33"] = shell_restore_probe(f)
    out["1.0.0/256"] = tls_timeout_probe(f)

    def record(key, valid, detail):
        out["1.0.0/" + key] = dict(status="pass" if valid else "fail", detail=detail, calls=f.calls)
        f.calls = []

    f.calls = []
    out["1.0.0/102"] = gateway_errors(f)
    f.calls = []
    with tempfile.TemporaryDirectory(prefix="q", dir=f.path.parent) as path:
        child = Fixture(f.binary, Path(path), f.trace.with_name("release-restart.log"))
        state = child.path / "state"
        args = ("server", "start", "--state-dir", str(state), "--config", str(child.config), "--json")
        try:
            before = child.parse(child.call(*args)) or {}
            child.setup()
            split = child.parse(child.api("session.new_split", session_id=child.sid, anchor_id=child.block,
                                           direction="horizontal", side="after", layout=fixture_layout())) or {}
            stopped = child.call("server", "stop", "--state-dir", str(state))
            socket_removed = not child.sock.exists()
            fresh = child.parse(child.call(*args)) or {}
            view = child.parse(child.api("session.view", session_id=child.sid)) or {}
            preserved = all(i in json.dumps(view.get("windows", []))
                            for i in [child.win, child.block, *split.get("block_ids", [])])
            valid = (bool(before.get("pid") and fresh.get("pid") and before["pid"] != fresh["pid"]
                          and split.get("block_ids")) and stopped["exit"] == 0 and socket_removed and preserved
                     and view.get("label") == child.label)
            f.calls = child.calls
            record("244", valid, "Private stop/start preserves the exact session label, window and split block IDs; programs and scrollback were not checked.")
            out["1.0.0/248"] = dict(out["1.0.0/244"], detail="Stop removes the old socket; immediate restart has a distinct server PID and restores the exact session, window and split IDs.")
            child.calls = []
            child.call("server", "stop", "--state-dir", str(state))
            started_empty = child.call(*args, "--restore=false")
            empty_view = child.parse(child.api("session.list"))
            transient = child.parse(child.call("new", "queue-transient", "--json", "--shell=none", "--", "/bin/cat")) or {}
            child.call("server", "stop", "--state-dir", str(state))
            restored = child.call(*args)
            ids = {s["session_id"] for s in (child.parse(child.api("session.list")) or {}).get("sessions", [])}
            f.calls = child.calls
            record("247", started_empty["exit"] == restored["exit"] == 0 and empty_view is not None
                   and not empty_view.get("sessions") and bool(transient.get("session_id"))
                   and child.sid in ids and transient["session_id"] not in ids,
                   "Detached --restore=false starts empty and does not overwrite the old snapshot; a subsequent restore brings back the original session only.")
            child.calls = []
            dropped = child.call("server", "stop", "--state-dir", str(state), "--discard")
            restarted = child.call(*args)
            sessions = (child.parse(child.api("session.list")) or {}).get("sessions", [])
            f.calls = child.calls
            record("246", dropped["exit"] == restarted["exit"] == 0 and not sessions,
                   "Stopping the running server with --discard leaves no sessions after the next start; stopped-server invocation was not tested.")
            child.calls = []
            child.call("server", "stop", "--state-dir", str(state))
            child.calls = []
            started = child.call(*args)
            stopped = child.call("server", "stop", "--state-dir", str(state))
            f.calls = child.calls
            record("250", started["exit"] == stopped["exit"] == 0 and not child.sock.exists(),
                   "Stops the private detached server immediately after start returns, without sleeps or intervening API calls.")
            out["1.0.0/239"] = dict(
                status="pass" if out["1.0.0/250"]["status"] == out["1.0.0/248"]["status"] == "pass" else "fail",
                detail="The private detached server stops immediately after startup without a not-running error; a separate stop-and-restart recovers the saved session and split.",
                calls=out["1.0.0/250"]["calls"] + out["1.0.0/248"]["calls"])
            child.calls = []
        finally:
            if child.sock.is_socket():
                child.call("server", "stop", "--state-dir", str(state))

    missing = f.path / "missing-release-endpoint"
    env = {**f.env, "REX_SERVER": "unix://" + str(missing), "REX_RUNTIME_DIR": str(f.path / "tmp")}
    args = [str(f.binary), "--timeout", "300ms", "ls"]
    proc = subprocess.run(args, cwd=f.path, env=env, capture_output=True, text=True, timeout=4)
    f.calls.append(dict(args=["REX_SERVER=" + env["REX_SERVER"], *args[1:]],
                        exit=proc.returncode, stdout=proc.stdout, stderr=proc.stderr))
    valid = proc.returncode != 0 and str(missing) in proc.stderr and not (f.path / "tmp" / "server.sock").exists()
    record("133", valid, "A missing Unix socket in REX_SERVER is named in the error and never starts the private default listener.")

    unreachable = env["REX_SERVER"]
    trials = []
    for selected, override in (([], env), (["-S", unreachable], {k: v for k, v in env.items() if k != "REX_SERVER"})):
        args = [*selected, "--timeout", "750ms", "ls"]
        before = time.monotonic()
        proc = subprocess.run([f.binary, *args], cwd=f.path, env=override, capture_output=True, text=True, timeout=4)
        elapsed = time.monotonic() - before
        result = dict(args=(["REX_SERVER=" + unreachable] if not selected else []) + args,
                      exit=proc.returncode, stdout=proc.stdout, stderr=proc.stderr, elapsed_seconds=elapsed)
        f.calls.append(result)
        trials.append(result)
    direct_env, explicit_flag = trials
    record("168", all(trial["exit"] != 0 and .65 <= trial["elapsed_seconds"] < 2
                     and str(missing) in trial["stderr"] for trial in trials)
           and "REX_SERVER: " in direct_env["stderr"] and not (f.path / "tmp" / "server.sock").exists(),
           "Both environment and flag selections wait for the private missing socket through the 750 ms timeout without starting another server; the environment diagnostic names REX_SERVER.")

    with socket.socket(socket.AF_UNIX) as listener:
        stalled = f.path / "stalled"
        listener.bind(str(stalled))
        listener.listen()
        accepted = threading.Event()
        finished = threading.Event()

        def hold():
            with listener.accept()[0]:
                accepted.set()
                finished.wait(4)

        worker = threading.Thread(target=hold, daemon=True)
        listener.settimeout(4)
        worker.start()
        args = ["-S", "unix://" + str(stalled), "--timeout", "750ms", "ls"]
        try:
            before = time.monotonic()
            proc = subprocess.run([f.binary, *args], cwd=f.path,
                                  env={k: v for k, v in env.items() if k != "REX_SERVER"},
                                  capture_output=True, text=True, timeout=4)
            elapsed = time.monotonic() - before
        finally:
            finished.set()
            worker.join()
        f.calls.append(dict(args=args, exit=proc.returncode, stdout=proc.stdout, stderr=proc.stderr,
                            elapsed_seconds=elapsed, accepted=accepted.is_set()))
        out["1.0.0/134"] = dict(
            status="pass" if accepted.is_set() and proc.returncode == 4 and str(stalled) in proc.stderr
            and "timed out after 750ms" in proc.stderr else "fail",
            calls=f.calls,
            detail="On a private Unix listener that never replies, the CLI exits 4 and names the endpoint and requested timeout.")
        record("136", accepted.is_set() and proc.returncode != 0 and .65 <= elapsed < 2
               and "did not answer" in proc.stderr and not (f.path / "tmp" / "server.sock").exists(),
               "A private Unix listener accepts the client but sends no reply; the CLI hits its requested timeout, says did not answer, and does not launch a second server.")
    stalled.unlink()

    env["REX_SERVER"] = f.endpoint
    live_args = [str(f.binary), "--autostart=false", "server", "status", "--json"]
    live = subprocess.run(live_args, cwd=f.path, env=env, capture_output=True, text=True, timeout=4)
    result = dict(args=["REX_SERVER=" + env["REX_SERVER"], *live_args[1:]],
                  exit=live.returncode, stdout=live.stdout, stderr=live.stderr)
    f.calls.append(result)
    explicit = f.parse(f.call("server", "status", "--json")) or {}
    status = f.parse(result) or {}
    record("207", bool(status.get("instance_id") and status["instance_id"] == explicit.get("instance_id")),
           "With no -S argument, server status via REX_SERVER reports the same instance ID as explicitly selecting the private Unix listener. Tailnet control and pairing were not exercised.")

    with tempfile.TemporaryDirectory(prefix="q", dir=f.path.parent) as path:
        child = Fixture(f.binary, Path(path), f.trace)
        argv = [str(child.binary), "server", "run", "--listen", child.endpoint, "--restore=false",
                "--state-dir", str(child.path / "state"), "--config", str(child.config)]
        with f.trace.with_name("release-pipe.log").open("w") as log:
            proc = subprocess.Popen(argv, cwd=child.path, env=child.env, stdout=subprocess.PIPE, stderr=log)
            try:
                reader = subprocess.Popen(["/usr/bin/tee"], stdin=proc.stdout, stdout=subprocess.DEVNULL)
                proc.stdout.close()
                try:
                    for _ in range(80):
                        if child.sock.is_socket() or proc.poll() is not None:
                            break
                        time.sleep(.05)
                    before = child.call("server", "status", "--json")
                finally:
                    reader.terminate()
                    reader.wait(timeout=3)
                child.calls.append(dict(args=["terminate pipe reader", "tee"], exit=reader.returncode, stdout="", stderr=""))
                created = child.call("new", "after-pipe-close", "--json", "--shell=none", "--", "/bin/cat")
                after = child.call("server", "status", "--json")
                live = proc.poll() is None
            finally:
                if proc.poll() is None:
                    proc.terminate()
                    try:
                        proc.wait(timeout=5)
                    except subprocess.TimeoutExpired:
                        proc.kill()
                        proc.wait()
        f.calls = [dict(args=argv[1:], exit=proc.returncode, stdout="", stderr=log.name), *child.calls]
        record("173", live and all(child.parse(r) is not None for r in (before, created, after)),
               "The private server answers status before and after its tee pipe reader is terminated, with a session creation between readbacks. SSH was not exercised.")

    created = f.parse(f.call("run", "-s", f.sid, "--json", "--keep-open", "--shell=none", "--", "/bin/sh", "-c",
                             'printf "BLOCK=%s\nSESSION=%s\n" "$REX_BLOCK" "${REX_SESSION-unset}"')) or {}
    block = next(iter(created.get("block_ids", [])), "")
    capture = f.call("capture", "-b", block, "--trim") if block else {"stdout": ""}
    selected = f.call("window", "ls", "-s", block, "--json") if block else {"stdout": ""}
    valid = bool(block and f"BLOCK={block}" in capture["stdout"] and "SESSION=unset" in capture["stdout"]
                 and f.win in selected["stdout"])
    if block:
        f.api("block.close", session_id=f.sid, block_id=block)
    record("92", valid, "A new terminal prints its exact REX_BLOCK and no REX_SESSION; -s <full block ID> selects its existing session.")

    with tempfile.TemporaryDirectory(prefix="q", dir=f.path.parent) as path:
        child = Fixture(f.binary, Path(path), f.trace)
        blocked = child.path / "state" / "unwritable"
        blocked.mkdir(mode=0o500)
        try:
            argv = [str(child.binary), "server", "run", "--listen", child.endpoint, "--restore=false",
                    "--state-dir", str(blocked), "--config", str(child.config)]
            try:
                proc = subprocess.run(argv, cwd=child.path, env=child.env, capture_output=True, text=True, timeout=4)
                result = dict(args=argv[1:], exit=proc.returncode, stdout=proc.stdout, stderr=proc.stderr)
            except subprocess.TimeoutExpired as err:
                result = dict(args=argv[1:], exit=None, stdout=(err.stdout or b"").decode(errors="replace"),
                              stderr=(err.stderr or b"").decode(errors="replace"), timed_out=True)
            f.calls = [result]
            record("236", result["exit"] not in (0, None) and str(blocked) in result["stderr"] and not child.sock.exists(),
                   "Starting with a private mode-0500 state directory fails, names that directory, and creates no reachable socket.")
            out["1.0.0/242"] = out["1.0.0/236"]
        finally:
            blocked.chmod(0o700)

    f.calls = [explicit_flag]
    record("241", explicit_flag["exit"] != 0 and str(missing) in explicit_flag["stderr"]
           and "rex server run --listen" in explicit_flag["stderr"]
           and not (f.path / "tmp" / "server.sock").exists() and not missing.exists(),
           "An explicit missing socket outside the private runtime directory is not autostarted; the error gives a foreground server command.")

    status, detail = hosts_fixture(f, "hosts check missing sockets", "")
    out["1.0.0/249"] = dict(status=status, detail=detail, calls=f.calls)
    f.calls = []
    status, detail = hosts_fixture(f, "hosts socket endpoints", "")
    out["1.0.0/245"] = dict(status=status, detail=detail, calls=f.calls)
    out["1.0.0/238"] = dict(status="pass" if status == out["1.0.0/249"]["status"] == "pass" else "fail",
                           detail=detail + " " + out["1.0.0/249"]["detail"],
                           calls=f.calls + out["1.0.0/249"]["calls"])
    f.calls = []

    long_socket = f.path / ("queue-" + "x" * 110) / "server.sock"
    argv = [str(f.binary), "server", "run", "--listen", "unix://" + str(long_socket), "--restore=false",
            "--state-dir", str(f.path / "state"), "--config", str(f.config)]
    try:
        proc = subprocess.run(argv, cwd=f.path, env=f.env, capture_output=True, text=True, timeout=4)
        f.calls.append(dict(args=argv[1:], exit=proc.returncode, stdout=proc.stdout, stderr=proc.stderr))
        valid = proc.returncode != 0 and str(long_socket) in proc.stderr and "REX_RUNTIME_DIR" in proc.stderr
    except subprocess.TimeoutExpired:
        f.calls.append(dict(args=argv[1:], exit=None, stdout="", stderr="fixture timeout"))
        valid = False
    record("268", valid, "Rejects a private Unix socket path over the OS limit, naming the path and REX_RUNTIME_DIR.")

    for name in ("run", "split", "new", "session new", "window new"):
        session = name in {"new", "session new"}
        command = [*name.split(), "--json", "--shell=none", "--keep-open",
                   "--env", "QUEUE_RELEASE_VALUE=queue-set", "--env", "QUEUE_RELEASE_COPY"]
        command += ["queue-env-release"] if session else ["-s", f.sid]
        command += ["--", "/bin/sh", "-c", 'printf "%s:%s\n" "$QUEUE_RELEASE_VALUE" "$QUEUE_RELEASE_COPY"']
        f.env["QUEUE_RELEASE_COPY"] = "queue-copy"
        try:
            result = f.parse(f.call(*command)) or {}
        finally:
            del f.env["QUEUE_RELEASE_COPY"]
        sid = result.get("session_id", f.sid)
        blocks = result.get("block_ids") or next(iter(result.get("initial_windows", [])), {}).get("block_ids", [])
        if not blocks:
            break
        captured = f.call("capture", "-s", sid, "-b", blocks[0], "--trim")
        if session:
            f.api("session.destroy", session_id=sid)
        else:
            f.api("block.close", session_id=sid, block_id=blocks[0])
        if "queue-set:queue-copy" not in captured["stdout"].splitlines():
            break
    else:
        name = None
    record("55", name is None, "Checks repeatable --env with one literal and one inherited value on each of five creation commands; restart persistence was not checked.")

    created = f.parse(f.call("run", "-s", f.sid, "--json", "--shell=none", "--keep-open", "--", "/bin/sh", "-c",
                            'awk \x27BEGIN { for (i=1;i<=4000;i++) printf "queue-large-%04d-abcdefghijklmnopqrstuvwxyz\\n", i }\x27')) or {}
    block = next(iter(created.get("block_ids", [])), "")
    valid = False
    if block:
        try:
            time.sleep(.3)
            captures = [f.call("capture", "-b", block, "--format", fmt) for fmt in ("text", "html")]
            valid = all(c["exit"] == 0 and len(c["stdout"]) > 65536 and "queue-large-0001-" in c["stdout"]
                        and "queue-large-4000-" in c["stdout"] for c in captures)
        finally:
            f.api("block.close", session_id=f.sid, block_id=block)
    record("297", valid, "Captures more than 64 KiB of private scrollback in text and HTML, including both endpoint markers.")

    target = f.parse(f.call("new", "queue-transfer-target", "--json", "--shell=none", "--", "/bin/cat")) or {}
    target_id = target.get("session_id")
    created = f.parse(f.call("window", "new", "-s", f.sid, "--json", "--keep-open", "--shell=none", "--",
                            "/bin/sh", "-c", 'printf "queue-before-move-%s\n" "$$"; exec /bin/cat')) or {}
    window = created.get("window_id")
    block = next(iter(created.get("block_ids", [])), None)
    valid = False
    owner = f.sid
    if target_id and window and block:
        try:
            sent = f.call("send", "-s", f.sid, "-b", block, "queue-before-send\n")
            before = f.call("capture", "-s", f.sid, "-b", block, "--trim")
            moved = f.call("window", "move", "-s", f.sid, window, "--to", target_id)
            if moved["exit"] == 0:
                owner = target_id
            sent_after = f.call("send", "-s", target_id, "-b", block, "queue-after-send\n")
            after = f.call("capture", "-s", target_id, "-b", block, "--trim")
            before_lines = before["stdout"].splitlines()
            after_lines = after["stdout"].splitlines()
            valid = (all(r["exit"] == 0 for r in (sent, before, moved, sent_after, after))
                     and any(re.fullmatch(r"queue-before-move-[0-9]+", line) for line in before_lines)
                     and before_lines == after_lines[:len(before_lines)]
                     and after_lines.count("queue-after-send") >= 2
                     and sum(line.startswith("queue-before-move-") for line in after_lines) == 1)
        finally:
            f.api("session.close_window", session_id=owner, window_id=window)
    if target_id:
        f.api("session.destroy", session_id=target_id)
    record("75", valid, "Moves the window and its exact pane, retaining the prior capture prefix and continuing the existing cat process without reprinting the startup marker.")
    return out


def fixture_layout():
    return {"block": {"flavor": "com.superlogical.terminal.shell", "options": {"command": ["/bin/cat"]}}}


def resume_executable_probe(f):
    with tempfile.TemporaryDirectory(prefix="q", dir=f.path.parent) as path:
        child = Fixture(f.binary, Path(path), f.trace.with_name("release-resume-executable.log"))
        name = "queue-resumable"
        bins = [child.path / directory for directory in ("original", "replacement")]
        for directory in bins:
            directory.mkdir()
            argv = ["/usr/bin/clang", "-x", "c", "-o", str(directory / name), "-"]
            compiled = subprocess.run(argv, cwd=child.path, env=child.env, capture_output=True,
                                      input="#include <unistd.h>\nint main(void) { sleep(30); return 0; }\n",
                                      text=True, timeout=10)
            child.calls.append(dict(args=argv, exit=compiled.returncode, stdout=compiled.stdout,
                                    stderr=compiled.stderr))
            if compiled.returncode:
                return dict(status="untested", calls=child.calls,
                            detail="Could not build the two private executable fixtures.")
        startup = child.path / "home" / ".zshrc"
        marker = child.path / "startup-path"
        child.config.write_text(
            f'rex.set("resume.trust.queue", {{command={{{json.dumps(name)}, "30"}}, detect=true}})\n')

        def set_path(directory):
            startup.write_text(f'export PATH="{directory}:$PATH"\n'
                               f'printf "%s\\n" "$PATH" > "{marker}"\n')
            child.calls.append(dict(args=["write .zshrc"], exit=0,
                                    stdout=startup.read_text(), stderr=""))

        def read_process(block, expected):
            deadline = time.monotonic() + 3
            while time.monotonic() < deadline:
                result = child.call("block", "call", "-b", block, "process")
                current = (child.parse(result) or {}).get("foreground") or {}
                if current.get("path") in expected:
                    return current
                time.sleep(.15)
            return {}

        def startup_used(directory):
            deadline = time.monotonic() + 2
            while time.monotonic() < deadline:
                if marker.is_file() and marker.read_text().startswith(str(directory) + ":"):
                    child.calls.append(dict(args=["read", str(marker)], exit=0,
                                            stdout=marker.read_text(), stderr=""))
                    return True
                time.sleep(.05)
            return False

        original, replacement = (str((directory / name).resolve()) for directory in bins)
        set_path(bins[0])
        started = {}
        restored = {}
        with child.server("--restore=true", setup=False):
            made = child.parse(child.call("new", "queue-resume-path", "--json",
                                          "--env", f"ZDOTDIR={startup.parent}")) or {}
            block = next((b for window in made.get("initial_windows", []) for b in window["block_ids"]), None)
            ready = block and read_process(block, {"/bin/zsh"}) and startup_used(bins[0])
            if ready and child.call("send", "-b", block, f"{name} 30\n")["exit"] == 0:
                started = read_process(block, {original})
                if started:
                    time.sleep(.5)
                else:
                    child.call("capture", "-b", block, "--trim")
        changed = False
        if started:
            set_path(bins[1])
            with child.server("--restore=true", setup=False):
                changed = startup_used(bins[1])
                restored = read_process(block, {original, replacement})
        valid = bool(changed and restored.get("path") == original and restored.get("pid") != started["pid"])
        return dict(status="pass" if valid else "fail" if changed else "untested", calls=child.calls,
                    detail="Detects a named executable from a private zsh PATH, then changes .zshrc to prefer a "
                           "different file with the same name. Requires the restored foreground PID to be new "
                           "and its executable path to match the original file. "
                           f"Original executable confirmed: {bool(started)}. Changed startup PATH confirmed: {changed}.")


def node_resume_probe(f, rename=True):
    node = shutil.which("node")
    if not node:
        return dict(status="untested", detail="Requires an installed Node executable.", calls=[])
    with tempfile.TemporaryDirectory(prefix="q", dir=f.path.parent) as path:
        child = Fixture(f.binary, Path(path), f.trace.with_name("resume-node.log"))
        script = child.path / "queue-resume.js"
        runs = child.path / "node-runs"
        script.write_text("""
const fs = require('node:fs');
const rename = process.argv.includes('rename');
const sourceMaps = process.execArgv.includes('--enable-source-maps');
if (rename) process.title = 'queue-renamed-node';
fs.appendFileSync(process.argv[2], JSON.stringify({
  pid: process.pid, title: process.title, sourceMaps
}) + '\\n');
setTimeout(() => {}, 30000);
""")
        command = [str(Path(node).resolve()), "--enable-source-maps", str(script), str(runs)]
        if rename:
            command.append("rename")
        child.config.write_text('rex.set("resume.trust.queue", {command={'
                                + ",".join(json.dumps(arg) for arg in command) + '}, detect=true})\n')

        def read_runs(count):
            entries = []
            for _ in range(30):
                if runs.is_file():
                    entries = [json.loads(line) for line in runs.read_text().splitlines() if line.endswith("}")]
                if len(entries) >= count:
                    break
                time.sleep(.1)
            child.calls.append(dict(args=["read", str(runs)], exit=0 if len(entries) >= count else 1,
                                    stdout=json.dumps(entries), stderr=""))
            return entries

        started = restored = []
        with child.server("--restore=true", setup=False):
            made = child.parse(child.call("new", "queue-node", "--json")) or {}
            block = next((b for window in made.get("initial_windows", []) for b in window["block_ids"]), None)
            if block and child.call("send", "-b", block, shlex.join(command) + "\n")["exit"] == 0:
                started = read_runs(1)
                if started:
                    child.call("block", "call", "-b", block, "process")
                    time.sleep(.6)
        if started:
            with child.server("--restore=true", setup=False):
                restored = read_runs(2)
                child.call("block", "call", "-b", block, "process")
        valid = (len(restored) == 2 and restored[0]["pid"] != restored[1]["pid"]
                 and all(entry["sourceMaps"] and (not rename or entry["title"] == "queue-renamed-node")
                         for entry in restored))
        return dict(status="pass" if valid else "differs-from-docs" if started else "untested",
                    detail="Attempts to auto-detect and restart a private Node script started with "
                           f"--enable-source-maps (process-title change: {rename}). Requires a new PID "
                           "and the same Node option, plus the same renamed title when applicable. "
                           "The actual pi executable was not tested.",
                    calls=child.calls)


def node_resume_release_probe(f):
    plain = node_resume_probe(f, rename=False)
    renamed = node_resume_probe(f)
    return dict(status=(renamed["status"] if plain["status"] == "pass" else plain["status"]),
                calls=plain["calls"] + renamed["calls"],
                detail=f"Node with --enable-source-maps: {plain['status']}; the same private script "
                       f"with process.title changed: {renamed['status']}. Requires a different PID "
                       "and the same Node option after restart. The actual pi executable was not tested.")


def preview_probes(f):
    out = {}
    for key, code in PREVIEW_LUA.items():
        f.calls = []
        result = f.call("do", "-s", f.sid, "-b", f.block, "-e", code)
        status, detail = expect(f, result, lambda _: True, "The Lua behavior assertion succeeded on the isolated host.")
        out[key] = dict(status=status, detail=detail, calls=f.calls)
    f.calls = []
    result = f.call("new", "cross-session", "--json", "--shell=none", "--", "/bin/cat")
    peer = f.parse(result)
    if peer:
        target = peer["initial_windows"][0]["block_ids"][0]
        code = "local b=assert(rex.block('shell',{session='cross-session'})); assert(b.id==rex.args.target)"
        result = f.call("do", "-s", f.sid, "-b", f.block, "-e", code, "target=" + target)
    status, detail = expect(f, result, lambda _: peer is not None, "A labeled block was resolved in the other private session.")
    out["1.0.2-preview.2/3"] = dict(status=status, detail=detail, calls=f.calls)
    f.calls = []
    startup = f.path / "home" / ".zshenv"
    marker = f.path / "startup-confirmed"
    startup.write_text("set -- queue-startup-overwrite\nprintf '%s' \"$1\" > " + str(marker) + "\n")
    try:
        result = f.call("run", "-s", f.sid, "--shell=/bin/zsh", "--wait", "--", "/usr/bin/true")
        status, detail = expect(f, result, lambda _: marker.is_file() and marker.read_text() == "queue-startup-overwrite",
                                "Private zsh startup changed positional arguments, but the requested executable still ran.")
    finally:
        startup.unlink()
    out["1.0.2-preview.3/4"] = dict(status=status, detail=detail, calls=f.calls)
    for key, command, field in (
        ("1.0.2-preview.2/2", ("server", "device-policy", "--json"), ""),
        ("1.0.2-preview.3/3", ("server", "status", "--json"), "device_policy"),
    ):
        f.calls = []
        result = f.call(*command)
        status, detail = expect(f, result, lambda r: isinstance(f.parse(r), dict) and (not field or field in f.parse(r)),
                                "Valid JSON for the host's existing policy state; no global policy was installed.")
        out[key] = dict(status=status, detail=detail, calls=f.calls)
    limitations = {
        "1.0.2-preview.3/1": ("platform-only", "Requires a Windows console and Windows server."),
        "1.0.2-preview.3/2": ("requires-client", "Requires a client consuming rex open and a separate benign loopback callback fixture."),
        "1.0.2-preview.3/6": ("platform-only", "Requires Git Bash, Windows, and a persistent restart fixture."),
        "1.0.2-preview.3/8": ("platform-only", "Requires the Windows service and Microsoft Store PowerShell."),
        "1.0.2-preview.3/9": ("platform-only", "Requires an isolated Linux OpenRC service fixture."),
        "1.0.2-preview.2/1": ("requires-client", "Policy enforcement needs managed disposable hosts; this runner must not install a device policy on the test machine."),
        "1.0.2-preview.2/4": ("untested", "Needs matched CPU benchmarks against preview.1 in both init.lua and rex do."),
        "1.0.2-preview.2/5": ("platform-only", "Requires Windows with WSL and its Rex boot service."),
        "1.0.2-preview.2/6": ("untested", "Needs matched artifacts of preview.1 and preview.2; bundled Stable versus latest Preview is not a comparable size baseline."),
        "1.0.2-preview.1/9": ("untested", "Needs matched CPU benchmarks against Stable for init.lua and rex do."),
        "1.0.2-preview.1/10": ("untested", "Requires the nushell binary and explicit argv verification."),
    }
    out.update({key: dict(status=status, detail=detail, calls=[]) for key, (status, detail) in limitations.items()})
    out["1.0.2-preview.3/5"] = resume_executable_probe(f)
    out["1.0.2-preview.3/7"] = node_resume_release_probe(f)
    f.calls = []
    go = Path.home() / "rex-trace/go/bin/go"
    if go.is_file():
        meta = subprocess.run([go, "version", "-m", f.binary], cwd=f.path, env=f.env,
                              capture_output=True, text=True, timeout=5)
        evidence = dict(args=["go", "version", "-m", str(f.binary)], exit=meta.returncode,
                        stdout="\n".join(line for line in meta.stdout.splitlines()
                                         if re.search(r"\sdep\s+tailscale\.com\s", line)), stderr=meta.stderr)
        f.calls.append(evidence)
        status, detail = expect(f, evidence, lambda x: bool(re.search(r"\btailscale\.com\s+v1\.106\.4\s", x["stdout"])),
                                "Go build metadata pins tailscale.com v1.106.4. Relay behavior and Windows shutdown were not exercised.")
    else:
        status, detail = "untested", "No local Go build-info reader; relay and shutdown behavior not exercised."
    out["1.0.2-preview.3/10"] = dict(status=status, detail=detail, calls=f.calls, kind="build-metadata")
    f.calls = []
    otool = Path("/usr/bin/otool")
    if otool.is_file():
        dump = subprocess.run([otool, "-tvV", f.binary, "-p", "_ghostty_version"], cwd=f.path, env=f.env,
                              capture_output=True, text=True, timeout=10)
        body = dump.stdout.split("_ghostty_version:\n", 1)[-1].split("\tret\n", 1)[0]
        evidence = dict(args=["otool", "-tvV", str(f.binary), "-p", "_ghostty_version"],
                        exit=dump.returncode, stdout=body[:1200], stderr=dump.stderr)
        f.calls.append(evidence)
        status, detail = expect(f, evidence, lambda x: 'literal pool for: "1.1.0' in x["stdout"],
                                "The linked VT engine's version function returns 1.1.0-dev+d515910ee, not the exact 1.1.0 release string.")
    else:
        status, detail = "untested", "No Mach-O disassembler for the linked VT version function."
    out["1.0.2-preview.3/11"] = dict(status=status, detail=detail, calls=f.calls, kind="build-metadata")
    f.calls = []
    path = f.path / "config" / "key-names.lua"
    accepted = ("browser_back", "media_play_pause", "numpad_up", "[BrowserBack]")
    rejected = ("key_q", "shift_left")
    path.write_text("\n".join(f'rex.bind("{key}", "pane.split")' for key in accepted))
    valid = f.call("config", "check", str(path), "--json")
    invalid = []
    for name in rejected:
        path.write_text(f'rex.bind("{name}", "pane.split")\n')
        invalid.append(f.call("config", "check", str(path), "--json"))
    status, detail = expect(f, valid, lambda x: all(r["exit"] == 1 and key in r["stdout"] + r["stderr"]
                                                    for key, r in zip(rejected, invalid)),
                            "Config accepts four documented names/positions and rejects key_q and shift_left.")
    out["1.0.2-preview.1/6"] = dict(status=status, detail=detail, calls=f.calls)
    f.calls = []
    for name in ("focus-history-b", "focus-history-c"):
        f.call("window", "new", "-s", f.sid, "--json", "--shell=none", name, "--", "/bin/cat")
    f.call("window", "focus", "-s", f.sid, f.win)
    r = f.call("run", "-s", f.sid, "--json", "--wait", "--shell=none", "--", "/bin/sleep", ".4")
    closed = (f.parse(r) or {}).get("window_id")
    def focus_restored(_):
        for _ in range(8):
            view = f.parse(f.api("session.view", session_id=f.sid)) or {}
            if closed and closed not in {w["window_id"] for w in view.get("windows", [])}:
                return view.get("active_window_id") == f.win
            time.sleep(.05)
        return False
    status, detail = expect(f, r, focus_restored,
                            "After the program's window exits, focus returns to the deliberately selected first window.")
    out["1.0.2-preview.1/3"] = dict(status=status, detail=detail, calls=f.calls)
    f.calls = []
    out["1.0.2-preview.1/8"] = preview_undo_retention(f)
    return out


def preview_undo_retention(f):
    status = f.parse(f.call("server", "status", "--json")) or {}
    try:
        with control.Control().connect(f, api_revision=status["api_revision"]) as peer:
            attached = peer.call("session.attach", session_id=f.sid)
            made = peer.call("session.new_window", session_id=f.sid, layout=fixture_layout()) or {}
            window = made.get("window_id")
            closed = peer.call("session.close_window", session_id=f.sid, window_id=window,
                               undoable_for_secs=120) if window else None
            after_close = peer.call("session.view", session_id=f.sid) or {}
            if closed is not None and window not in {w["window_id"] for w in after_close.get("windows", [])}:
                start = time.monotonic()
                time.sleep(61)
                f.calls.append(dict(args=["wait beyond previous 60-second limit"], exit=0,
                                    elapsed_seconds=time.monotonic() - start, stdout="", stderr=""))
            undone = peer.call("client.undo_close")
            restored = peer.call("session.view", session_id=f.sid) or {}
            valid = (attached is not None and closed is not None and undone is not None and bool(after_close)
                     and window not in {w["window_id"] for w in after_close.get("windows", [])}
                     and window in {w["window_id"] for w in restored.get("windows", [])})
    except (KeyError, OSError, EOFError, ValueError) as err:
        f.calls.append(dict(args=["control", "preview undo retention"], exit=1, stdout="", stderr=str(err)))
        valid = False
    return dict(status="pass" if valid else "fail", calls=f.calls,
                detail="An attached control client requests 120 seconds on window close and restores the same window ID after the former 60-second limit. The 600-second cap, panes and sessions were not checked.")


def transfer_begin_fixture(f, method):
    filesystem = method.startswith("com.superlogical.fs.")
    download = method.endswith(".download_begin")
    marker = f.path / "queue-transfer-marker"
    marker.write_bytes(b"queue-transfer-data")
    temporary = None
    try:
        with control.Control().connect(f) as peer:
            if peer.call("session.attach", session_id=f.sid) is None:
                return "fail", "Could not attach to the private transfer session."
            if filesystem:
                created = peer.call("session.new_block", session_id=f.sid, flavor="com.superlogical.fs.fs") or {}
                temporary = created.get("block_id")
                if temporary is None:
                    return "fail", "Could not create the isolated filesystem block."
            args = {"ref": ("download:" if download else "upload:") + str(uuid4())}
            if download:
                args.update({"paths": [str(marker)]} if filesystem else {"path": str(marker)})
            elif filesystem:
                args.update(path=str(f.path), roots=1, entries=1, size=marker.stat().st_size)
            else:
                args.update(name=marker.name, size=marker.stat().st_size)
            r = peer.call(method, session_id=f.sid, block_id=temporary or f.block, args=args) or {}
            valid = bool(r.get("ticket")) and r.get("expires_in_ms", 0) > 0
            if download:
                valid = valid and r.get("size") == marker.stat().st_size
                valid = valid and (r.get("entries") == 1 if filesystem else r.get("name") == marker.name)
            if filesystem and not download:
                valid = valid and r.get("path") == str(f.path)
            return ("pass" if valid else "fail"), "Transfer begin returns a ticket and expected file or destination metadata; stream consumption is not covered."
    finally:
        if temporary:
            f.api("block.close", session_id=f.sid, block_id=temporary)
        marker.unlink(missing_ok=True)


def clipboard_fixture(f, event=False):
    marker = "queue-clipboard"
    encoded = base64.b64encode(marker.encode()).decode()
    with control.Control().connect(f) as peer:
        peer.call("session.attach", session_id=f.sid)
        command = f"/bin/sleep .2; printf '\\033]52;c;{encoded}\\007'; exec /bin/cat"
        created = peer.call("session.new_window", session_id=f.sid, layout={"block": {
            "flavor": "com.superlogical.terminal.shell",
            "options": {"command": ["/bin/sh", "-c", command]}}}) or {}
        block = next(iter(created.get("block_ids", [])), None)
        if not block:
            return "fail", "The terminal issuing the private OSC 52 marker did not start."
        try:
            if event:
                valid = peer.await_event("block_event", lambda item: item.get("block_id") == block
                                         and item.get("name") == "clipboard_written"
                                         and item.get("payload", {}).get("text") == marker, timeout=f.request_timeout)
                return ("pass" if valid else "fail"), "The persistent attached peer receives the OSC 52 event from the exact private block."
            result = wait_for_value(
                lambda: peer.call("com.superlogical.terminal.clipboard_read", session_id=f.sid, block_id=block, args={}),
                lambda value: (value or {}).get("data") == marker, f.request_timeout)
            return ("pass" if (result or {}).get("data") == marker else "fail"), "Reads the exact OSC 52 marker from the private terminal's clipboard record."
        finally:
            peer.call("block.close", session_id=f.sid, block_id=block)


def control_fixture(f, method):
    try:
        with control.Control().connect(f) as peer:
            if method == "client_connection_changed":
                peer.call("session.attach", session_id=f.sid)
                with control.Control().connect(f) as watched:
                    watched.call("session.attach", session_id=f.sid)
                    watched_id = watched.client_id
                valid = peer.await_event(method, lambda event: event["client_id"] == watched_id
                                         and event["connection_state"] == "lost")
            elif method in {"client.perform", "client.reply"}:
                with control.Control().connect(f) as target:
                    args = {"client_id": target.client_id, "action": "queue.test",
                            "args": {"fixture": 42}, "origin": "cli", "timeout_ms": 1500}
                    request = peer.request("client.perform", **args)
                    event = {}
                    def capture(item):
                        if item.get("action") != args["action"] or item.get("args") != args["args"]:
                            return False
                        event.update(item)
                        return True
                    delivered = target.await_event("client_perform_requested", capture)
                    ack = target.call("client.reply", call_id=event["call_id"], result={"fixture": 42}) if delivered else None
                    returned = peer.receive(request, "client.perform", args) or {}
                    valid = ack is not None and returned.get("performed_by") == target.client_id
                    valid = valid and returned.get("result") == {"fixture": 42}
            elif method in {"client.inspect", "client.set_label", "client_changed"}:
                if method == "client_changed":
                    with control.Control().connect(f) as observer:
                        observer.call("session.attach_all", event_scope="all")
                        r = peer.call("client.set_label", label="queue-ws")
                        valid = r is not None and observer.await_event(
                            "client_changed", lambda item: item["client"].get("client_id") == peer.client_id
                            and item["client"].get("info", {}).get("label") == "queue-ws")
                else:
                    r = peer.call("client.set_label", label="  queue-ws  ")
                    inspected = peer.call("client.inspect", client_id=peer.client_id) or {}
                    valid = r is not None and inspected.get("client", {}).get("info", {}).get("label") == "queue-ws"
            elif method in {"client.keymap", "client.set_script"}:
                r = peer.call("client.set_script", scripts=[{"name": "queue.lua",
                              "source": 'rex.bind("ctrl+g",function() return true end)'}])
                keymap = peer.call("client.keymap") or {}
                valid = r is not None and "ctrl+g" in (r.get("bindings") or []) and "ctrl+g" in json.dumps(keymap)
            else:
                attached = peer.call("session.attach", session_id=f.sid)
                if attached is None:
                    return "fail", "Could not attach private control peer to the session."
                if method == "client.action":
                    r = peer.call(method, action="com.superlogical.terminal.size", args={},
                                  session_id=f.sid, block_id=f.block)
                    valid = r is not None and (r.get("result") or {}).get("columns", 0) > 0
                elif method == "client.key":
                    peer.call("client.set_script", scripts=[{"source": 'rex.bind("ctrl+g",function() return true end)'}])
                    key = {"key": "key_g", "mods": "ctrl", "unshifted_codepoint": 103, "action": "press"}
                    r = peer.call(method, session_id=f.sid, block_id=f.block, key=key) or {}
                    valid = r.get("handled") is True
                elif method == "client.undo_close":
                    split = peer.call("session.new_split", session_id=f.sid, anchor_id=f.block,
                                      direction="horizontal", side="after", layout=fixture_layout()) or {}
                    block = next(iter(split.get("block_ids", [])), None)
                    if not block:
                        return "fail", "Could not create the private split to close and reopen."
                    close = peer.call("block.close", session_id=f.sid, block_id=block, undoable=True)
                    absent = peer.call("session.view", session_id=f.sid) or {}
                    restored = peer.call(method)
                    view = peer.call("session.view", session_id=f.sid) or {}
                    valid = (close is not None and restored is not None and bool(absent)
                             and block not in json.dumps(absent.get("windows", []))
                             and block in json.dumps(view.get("windows", [])))
                    return ("pass" if valid else "fail"), "Undo restores the exact closed split block ID to the private session view."
                elif method == "data.connect":
                    r = peer.call(method, session_id=f.sid, block_id=f.block,
                                  data_ref_id="terminal", subprotocol="rex.data.terminal.v1") or {}
                    valid = bool(r.get("ticket")) and r.get("expires_in_ms", 0) > 0
                else:
                    owned = peer.call("session.own_block", session_id=f.sid, block_ids=[f.block], mode="take") or {}
                    valid = owned.get("blocks") == [{"block_id": f.block, "owner": peer.client_id}]
                    if method == "session.disown_block":
                        released = peer.call(method, session_id=f.sid, block_ids=[f.block]) or {}
                        valid = valid and released.get("blocks") == [{"block_id": f.block}]
    except (OSError, EOFError, ValueError) as err:
        f.calls.append(dict(args=["control", method], exit=1, stdout="", stderr=str(err)))
        return "fail", "Private control transport did not complete."
    return ("pass" if valid else "fail"), "Persistent private control connection confirms the exact client or block state."


def terminal_process_event(f, name, command, *, verify_ports=False):
    with socket.socket() as sock:
        sock.bind(("127.0.0.1", 0))
        port = sock.getsockname()[1]
    command = [str(port) if arg == "{port}" else arg for arg in command]
    with control.Control().connect(f) as peer:
        peer.sock.settimeout(15)
        peer.call("session.attach", session_id=f.sid)
        window = peer.call("session.new_window", session_id=f.sid, layout={"block": {
            "flavor": "com.superlogical.terminal.shell", "options": {"command": command}}}) or {}
        block = next(iter(window.get("block_ids", [])), None)
        if not block:
            return "fail", "Could not start the isolated terminal process."

        def owner(body):
            processes = {process["pid"]: process for process in body.get("processes", [])}
            return next((item["pid"] for item in body.get("ports", [])
                         if isinstance(item, dict) and item.get("port") == port and item.get("protocol") == "tcp"
                         and processes.get(item.get("pid"), {}).get("path") == "/usr/bin/nc"), None)

        observed_owner = None

        def matches(item):
            nonlocal observed_owner
            if item.get("name") != name.split(".", 1)[1] or item.get("block_id") != block:
                return False
            body = item.get("payload", {})
            if name == "terminal.ports_changed":
                if verify_ports:
                    observed_owner = owner(body)
                    return observed_owner is not None
                return any(p == port or (isinstance(p, dict) and p.get("port") == port) for p in body.get("ports", []))
            return False
        try:
            valid = peer.await_event("block_event", matches, timeout=peer.sock.gettimeout())
            if verify_ports:
                result = f.call("block", "call", "-s", f.sid, "-b", block, "ports")
                valid = valid and owner(f.parse(result) or {}) == observed_owner
                detail = "The ports method and ports_changed event identify the same fixture TCP port and nc owner PID."
                return ("pass" if valid else "fail"), detail
            detail = f"{name} matches the fixture port from its own block."
            return ("pass", detail) if valid else ("fail", "No event matched within 15 seconds: " + detail)
        finally:
            f.api("block.close", session_id=f.sid, block_id=block)


def event(f, name):
    if name in {"client_changed", "client_connection_changed"}:
        return control_fixture(f, name)
    if name == "terminal.clipboard_written":
        return clipboard_fixture(f, event=True)
    if name in {"terminal.selection_copied", "terminal.url_clicked"}:
        return "requires-client", "Needs a native terminal client to select text or click a rendered hyperlink."
    if name == "terminal.ports_changed":
        return terminal_process_event(f, name, ["/usr/bin/nc", "-l", "127.0.0.1", "{port}"])
    if name == "terminal.program_resume_changed":
        probe = resume_records_fixture(f)
        f.calls.extend(probe["calls"])
        return probe["status"], probe["detail"]
    terminal_reports = {
        "terminal.pwd_changed": ("7;file://localhost/queue-pwd", {"pwd": "file://localhost/queue-pwd"}),
        "terminal.title_changed": ("0;queue-title", {"title": "queue-title"}),
        "terminal.desktop_notification": ("777;notify;queue-notify;queue-body",
                                          {"title": "queue-notify", "body": "queue-body"}),
        "terminal.progress_report": ("9;4;1;42", {"state": "set", "progress": 42}),
        "terminal.program_status_changed": ("7501;state=done:id=queue-status", {"id": "queue-status"}),
        "terminal.program_status_removed": ("7501;state=done:id=queue-status\x07\x1b]7501;state=clear:id=queue-status",
                                            {"ids": ["queue-status"]}),
    }
    triggers = {
        "window_closed": ("session.close_window", {"session_id": f.sid, "window_id": f.win}),
        "window_label_changed": ("session.set_window_label", {"session_id": f.sid, "window_id": f.win, "label": "event-window"}),
        "session_label_changed": ("session.set_label", {"session_id": f.sid, "label": "event-session"}),
        "keymap_changed": ("server.config_reload", {}),
        "session_destroyed": ("session.destroy", {"session_id": f.sid}),
        "window_created": ("session.new_window", {"session_id": f.sid, "window_label": "event-window",
                            "layout": {"block": {"flavor": "com.superlogical.terminal.shell"}}}),
        "block_created": ("session.new_split", {"session_id": f.sid, "anchor_id": f.block,
                           "direction": "horizontal", "side": "after",
                           "layout": {"block": {"flavor": "com.superlogical.terminal.shell"}}}),
        "session_view_changed": ("session.set_window_label", {"session_id": f.sid, "window_id": f.win, "label": "event-revision"}),
        "hosts_changed": ("hosts.put", {"host": {"label": "queue-event-host", "endpoints": ["ssh://localhost:1"]}}),
        "terminal.size_changed": ("com.superlogical.terminal.resize",
                                  {"session_id": f.sid, "block_id": f.block, "args": {"columns": 61, "rows": 19}}),
        "terminal.child_exited": ("session.new_window", {"session_id": f.sid,
            "layout": {"block": {"flavor": "com.superlogical.terminal.shell",
                                 "options": {"command": ["/bin/sh", "-c", "exit 7"]}}}}),
    }
    fields = {"window_closed": "window_id", "window_label_changed": "label", "session_label_changed": "label",
              "keymap_changed": "generation", "session_destroyed": "session_id", "window_created": "window_id",
              "block_created": "block_id", "session_view_changed": "revision", "hosts_changed": "hash",
              "terminal.size_changed": "columns", "terminal.child_exited": "exit_code"}
    if name in terminal_reports:
        osc, expected = terminal_reports[name]
        triggers[name] = ("session.new_window", {"session_id": f.sid, "layout": {"block": {
            "flavor": "com.superlogical.terminal.shell",
            "options": {"command": ["/usr/bin/printf", "\\033]" + osc + "\\007"]}}}})
    elif name not in triggers:
        return "untested", "No matching headless trigger fixture."
    terminal = name.startswith("terminal.")
    kind = "block_event" if terminal else name
    with control.Control().connect(f) as observer:
        if observer.call("session.attach_all", event_scope="all") is None:
            return "fail", "Private observer did not receive a successful session.attach_all reply."
        method, args = triggers[name]
        r = f.api(method, **args)
        created = f.parse(r) if terminal and method == "session.new_window" else None
        target_blocks = (created or {}).get("block_ids", []) if method == "session.new_window" else [f.block]

        def matches(payload):
            if terminal:
                if (payload.get("creator_name") != "com.superlogical.terminal"
                        or payload.get("block_id") not in target_blocks
                        or "terminal." + payload.get("name", "") != name):
                    return False
                payload = payload.get("payload", {})
                if name in terminal_reports:
                    return all(payload.get(k) == v for k, v in expected.items())
            field = fields[name]
            target = {"terminal.size_changed": 61, "terminal.child_exited": 7}.get(name)
            return field in payload and (target is None or payload[field] == target)

        timeout = f.request_timeout
        matched = r["exit"] == 0 and observer.await_event(kind, matches, timeout=timeout)
    detail = (f"Observed {name} with {expected!r} from the new private terminal."
              if name in terminal_reports else f"Observed {name} with {fields[name]}.")
    if r["exit"] == 0 and not matched:
        return "fail", f"No matching {name} within {timeout} seconds after the trigger."
    return expect(f, r, lambda _: matched, detail)


def main():
    parser = argparse.ArgumentParser()
    parser.add_argument("--binary", required=True, type=Path)
    parser.add_argument("--logdir", required=True, type=Path)
    parser.add_argument("--only", nargs="+")
    parser.add_argument("--preview-probes", action="store_true")
    parser.add_argument("--stable-release-probes", action="store_true")
    args = parser.parse_args()
    binary = args.binary.resolve()
    assert binary.is_relative_to(Path.home() / "rex-trace"), "use the archived bundled copy, never the installed app"
    assert args.logdir.is_dir(), "create a unique log directory first"
    evidence = {}
    all_rows = list(rows())
    if args.only:
        all_rows = [(group, line) for group, line in all_rows if row_id(group, line) in args.only]
        assert len(all_rows) == len(set(args.only)), args.only
    for section in sorted(SECTIONS):
        if not any(group == section for group, _ in all_rows):
            continue
        with tempfile.TemporaryDirectory(prefix="q", dir=Path.home() / "rex-trace") as path:
            f = Fixture(binary, Path(path), args.logdir / f"{section}.log")
            with f.server():
                for group, line in all_rows:
                    if group != section:
                        continue
                    signature, _, flag = re.search(r"^\- \*\*`([^`]+)`( · `([^`]+)`)?", line).groups()
                    f.calls = []
                    if section == "CLI":
                        status, why = cli(f, signature, flag or "")
                    elif section.startswith("API"):
                        status, why = api(f, signature)
                    elif section == "Events":
                        status, why = event(f, signature)
                        if signature in {"window_closed", "session_destroyed"}:
                            f.setup()
                    else:
                        status, why = lua(f, signature)
                    evidence[row_id(group, line)] = {"section": section, "item": signature, "variant": flag,
                                                     "status": status, "detail": why, "calls": f.calls}
    out = {"binary_sha256": hashlib.sha256(binary.read_bytes()).hexdigest(), "results": evidence}
    if args.preview_probes or args.stable_release_probes:
        assert not (args.preview_probes and args.stable_release_probes)
        channel, probe = ("preview", preview_probes) if args.preview_probes else ("stable", stable_release_probes)
        with tempfile.TemporaryDirectory(prefix="q", dir=Path.home() / "rex-trace") as path:
            fixture = Fixture(binary, Path(path), args.logdir / f"{channel}-release.log")
            with fixture.server():
                out["release_probes"] = probe(fixture)
        print(f"{channel.title()} release probes:", dict(Counter(probe["status"] for probe in out["release_probes"].values())))
    (args.logdir / "results.json").write_text(json.dumps(out, ensure_ascii=False, indent=2) + "\n")
    for section in sorted(SECTIONS):
        print(section, dict(Counter(r["status"] for r in evidence.values() if r["section"] == section)))
    print(f"Recorded {len(evidence)} queue rows")


if __name__ == "__main__":
    main()
