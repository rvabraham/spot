"""Compare the same native Windows Rex CLI against Rex and Spot over named pipes."""

import argparse
from collections import Counter
import contextlib
import ctypes
from ctypes import wintypes
import hashlib
import io
import json
import os
from pathlib import Path
import runpy
import subprocess
import tempfile
import time


CONTROL = runpy.run_path(str(Path(__file__).with_name("fixture-control.py")))["Control"]
PIPE_PREFIX = "npipe:////./pipe/"


class PipeReader(io.RawIOBase):
    def __init__(self, stream):
        self.stream = stream

    def readable(self):
        return True

    def readinto(self, out):
        result = self.stream.read(len(out))
        out[:len(result)] = result
        return len(result)


class PipeStream:
    def __init__(self, path, timeout):
        import msvcrt

        api = ctypes.WinDLL("kernel32", use_last_error=True)
        create = api.CreateFileW
        create.argtypes = [wintypes.LPCWSTR, wintypes.DWORD, wintypes.DWORD, wintypes.LPVOID,
                           wintypes.DWORD, wintypes.DWORD, wintypes.HANDLE]
        create.restype = wintypes.HANDLE
        # SECURITY_SQOS_PRESENT | SECURITY_IDENTIFICATION: the server can identify us.
        deadline = time.monotonic() + timeout
        while True:
            handle = create(path, 0xc0000000, 0, None, 3, 0x110000, None)
            if handle != wintypes.HANDLE(-1).value:
                break
            error = ctypes.get_last_error()
            if error != 231 or time.monotonic() >= deadline:  # PIPE_BUSY
                raise ctypes.WinError(error)
            time.sleep(.01)
        self.handle = handle
        try:
            self.fd = msvcrt.open_osfhandle(handle, os.O_BINARY | os.O_RDWR)
        except OSError:
            api.CloseHandle.argtypes = [wintypes.HANDLE]
            api.CloseHandle(handle)
            raise
        self.peek = api.PeekNamedPipe
        self.peek.argtypes = [wintypes.HANDLE, wintypes.LPVOID, wintypes.DWORD,
                              wintypes.LPDWORD, wintypes.LPDWORD, wintypes.LPDWORD]
        self.peek.restype = wintypes.BOOL
        self.timeout = timeout

    def close(self):
        os.close(self.fd)

    def makefile(self, mode):
        if mode != "rb":
            raise ValueError(mode)
        return io.BufferedReader(PipeReader(self))

    def gettimeout(self):
        return self.timeout

    def settimeout(self, timeout):
        self.timeout = timeout

    def sendall(self, data):
        while data:
            written = os.write(self.fd, data)
            if not written:
                raise EOFError("named pipe write returned zero bytes")
            data = data[written:]

    def read(self, size):
        deadline = time.monotonic() + self.timeout
        available = wintypes.DWORD()
        while True:
            if not self.peek(self.handle, None, 0, None, ctypes.byref(available), None):
                error = ctypes.get_last_error()
                if error in (109, 233):  # BROKEN_PIPE, PIPE_NOT_CONNECTED
                    return b""
                raise ctypes.WinError(error)
            if available.value:
                return os.read(self.fd, min(size, available.value))
            if time.monotonic() >= deadline:
                raise TimeoutError("waiting for named pipe data")
            time.sleep(.01)


class Fixture:
    request_timeout = 5

    def __init__(self, path, client, binary, revision):
        self.path, self.client, self.binary = path, client, binary
        self.revision = revision
        suffix = hashlib.sha256(str(path).encode()).hexdigest()[:24]
        self.name = f"parity-{suffix}"
        self.endpoint = PIPE_PREFIX + self.name
        self.calls = []
        self.env = os.environ.copy()
        self.env.update(REX_AUTOSTART="0", SPOT_AUTOSTART="0")
        self.env.update(EDITOR="parity-editor.cmd", VISUAL="parity-visual.cmd",
                        WINDOWS_PARITY_MARKER="parity-inherited")
        bin_dir = path / "bin"
        bin_dir.mkdir()
        (bin_dir / "parity-editor.cmd").write_text("@echo parity-editor-on-path\n", encoding="ascii")
        self.env["PATH"] = str(bin_dir) + os.pathsep + self.env.get("PATH", "")
        for brand in ("REX", "SPOT"):
            self.env.pop(f"{brand}_SERVER", None)
            self.env[f"{brand}_RUNTIME_DIR"] = str(path)
        self.config = path / "init.lua"
        self.config.write_text("-- Windows parity fixture\n", encoding="utf-8")

    def control_stream(self):
        return contextlib.closing(PipeStream("\\\\.\\pipe\\" + self.name, self.request_timeout))

    def cli(self, *args, binary=None):
        proc = subprocess.run([binary or self.client, "-S", self.endpoint, "--autostart=false",
                               "--timeout=5s", *args], capture_output=True, text=True,
                              encoding="utf-8", errors="replace", cwd=self.path, env=self.env,
                              timeout=20)
        self.calls.append(dict(args=args, exit=proc.returncode, stdout=proc.stdout, stderr=proc.stderr))
        return proc

    @contextlib.contextmanager
    def server(self):
        with (self.path / "server.log").open("wb") as log:
            proc = subprocess.Popen([self.binary, "server", "run", "--listen", self.endpoint,
                                     "--config", self.config, "--restore=false"],
                                    cwd=self.path, env=self.env, stdout=log, stderr=log)
            try:
                deadline = time.monotonic() + 10
                while True:
                    if proc.poll() is not None:
                        raise RuntimeError(f"Server exited {proc.returncode}; see {log.name}")
                    try:
                        with self.control_stream():
                            break
                    except OSError:
                        if time.monotonic() >= deadline:
                            raise RuntimeError(f"Named pipe not ready; see {log.name}")
                        time.sleep(.05)
                yield
            finally:
                if proc.poll() is None:
                    try:
                        self.cli("server", "stop", binary=self.binary)
                        proc.wait(timeout=5)
                    except subprocess.TimeoutExpired:
                        proc.kill()
                        proc.wait()
                (self.path / "calls.json").write_text(json.dumps(self.calls, indent=2), encoding="utf-8")


def exercise(f):
    rows = {}

    def row(name, check):
        try:
            rows[name] = {"pass": bool(check())}
        except (ValueError, OSError, EOFError, KeyError, IndexError, subprocess.TimeoutExpired) as exc:
            rows[name] = {"pass": False, "error": str(exc)}

    def js(*args):
        result = f.cli(*args, "--json")
        if result.returncode:
            raise ValueError(result.stderr.strip())
        return json.loads(result.stdout)

    def wire(method, check):
        with CONTROL().connect(f, api_revision=f.revision) as peer:
            result = peer.call(method)
            return result is not None and check(result)

    def new():
        result = js("new", "portable")
        return (result["session_id"].startswith("session:") and
                result["initial_windows"][0]["block_ids"][0].startswith("block:"))

    def run(label, shell, *command, code=0):
        args = ("--shell", shell) if shell else ()
        result = f.cli("run", "-s", "portable", "--label", label, "--keep-open",
                       "--wait", *args, "--", *command)
        return result.returncode == code and result.stdout.strip().startswith("block:")

    def capture(label, marker):
        result = f.cli("capture", "-s", "portable", "-b", label)
        return result.returncode == 0 and marker in result.stdout

    def cli_matches(args, code, *phrases):
        result = f.cli(*args, binary=f.binary)
        output = (result.stdout + result.stderr).lower()
        return (result.returncode == 0) == (code == 0) and all(p.lower() in output for p in phrases)

    row("wire.status", lambda: wire("server.status", lambda p: any(
        entry["transport"] == "named_pipe" and entry["primary"] for entry in p["listeners"])))
    row("wire.whoami", lambda: wire("server.whoami", lambda p: (
        p["principal"]["kind"] == "windows_peer" and
        p["principal"]["pid"] == os.getpid() and p["principal"]["sid"].startswith("S-1-"))))
    row("wire.version", lambda: wire("server.version", lambda p: bool(p["rex_version"])))
    row("wire.empty", lambda: wire("session.list", lambda p: p["sessions"] == []))
    row("shell.status", lambda: js("server", "status")["session_count"] == 0)
    row("shell.new", new)
    row("shell.ls", lambda: any(s["label"] == "portable" for s in js("ls")["sessions"]))
    row("shell.run-direct", lambda: run("direct", "none", "cmd.exe", "/d", "/c", "echo native-direct"))
    row("shell.capture-direct", lambda: capture("direct", "native-direct"))
    row("shell.run-default", lambda: run("default", None, "cmd.exe", "/d", "/c", "echo native-default"))
    row("shell.capture-default", lambda: capture("default", "native-default"))
    row("shell.exit-status", lambda: run("exit7", "none", "cmd.exe", "/d", "/c", "exit", "7", code=7))
    row("shell.wsl", lambda: run("wsl", "none", "wsl.exe", "-d", "Ubuntu", "--exec", "/bin/echo", "native-wsl")
        and capture("wsl", "native-wsl"))
    row("shell.config-reload", lambda: f.cli("config", "reload").returncode == 0)
    row("shell.inherited-environment", lambda: run("inherited", "none", "cmd.exe", "/d", "/c",
        "echo %WINDOWS_PARITY_MARKER%") and capture("inherited", "parity-inherited"))
    row("shell.editor-on-path", lambda: run("editor", "none", "cmd.exe", "/d", "/c",
        "%EDITOR%") and capture("editor", "parity-editor-on-path"))
    row("shell.visual-inheritance", lambda: run("visual", "none", "cmd.exe", "/d", "/c",
        "echo %VISUAL%") and capture("visual", "parity-visual.cmd"))
    row("shell.config-edit-unknown", lambda: cli_matches(("config", "edit"), 1, 'unknown command "edit"'))
    row("shell.install-validates-before-registration", lambda: cli_matches(
        ("server", "install", "--user", "--", "--not-a-server-option"), 1, "unknown flag", "not-a-server-option"))
    row("shell.service-install-help", lambda: cli_matches(("server", "install", "--help"), 0,
        "windows service", "administrator", "password"))
    row("shell.elevation-help", lambda: cli_matches(("server", "start", "--help"), 0,
        "--elevated", "administrator"))
    for name, args, phrases in (
        ("config-help", ("config", "--help"), ("check", "reload")),
        ("run-help", ("run", "--help"), ("--wait", "--shell", "--keep-open")),
        ("capture-help", ("capture", "--help"), ("--block", "--session")),
        ("server-help", ("server", "--help"), ("install", "logs", "run", "start", "status", "stop")),
        ("block-help", ("block", "--help"), ("close", "list", "send-key")),
        ("window-help", ("window", "--help"), ("close", "list")),
        ("api-help", ("api", "--help"), ("call", "describe", "list")),
        ("unknown-subcommand", ("server", "no-such-command"), ('unknown command "no-such-command"',)),
        ("unknown-flag", ("config", "check", "--no-such-flag"), ("unknown flag", "no-such-flag")),
    ):
        row("shell." + name, lambda: cli_matches(args, 1 if name.startswith("unknown-") else 0, *phrases))
    row("shell.ctrl-break-validation", lambda: (r := f.cli("send-key", "ctrl+break")).returncode != 0
        and "unknown key" in r.stderr)
    row("shell.kill", lambda: f.cli("kill", "portable").returncode == 0)
    return rows


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    for arg in ("spot", "stable", "preview", "trace_dir"):
        parser.add_argument(arg, type=lambda value: Path(value).resolve())
    args = parser.parse_args()
    if os.name != "nt":
        parser.error("This harness requires native Windows")
    trace = Path(tempfile.mkdtemp(prefix="windows-parity-", dir=args.trace_dir))
    report = {}
    for channel, revision in (("stable", 31), ("preview", 57)):
        rex = getattr(args, channel)
        outcomes = report[channel] = {}
        for backend, binary in (("rex", rex), ("spot", args.spot)):
            work = trace / f"{channel}-{backend}"
            work.mkdir()
            f = Fixture(work, rex, binary, revision)
            with f.server():
                outcomes[backend] = exercise(f)
        reference = outcomes["rex"]
        matches = Counter(name.partition(".")[0] for name, value in reference.items()
                          if value["pass"] and outcomes["spot"][name]["pass"])
        passing = Counter(name.partition(".")[0] for name, value in reference.items() if value["pass"])
        print(f"{channel}: {matches.total()}/{passing.total()} real-Rex-passing rows "
              f"(shell {matches['shell']}/{passing['shell']}, wire {matches['wire']}/{passing['wire']})")
        for name, value in reference.items():
            if not value["pass"]:
                print(f"  excluded (reference failed): {name}")
            elif not outcomes["spot"][name]["pass"]:
                print(f"  mismatch: {name}")
    (trace / "parity.json").write_text(json.dumps(report, indent=2), encoding="utf-8")
    print(f"Evidence: {trace}")


if __name__ == "__main__":
    main()
