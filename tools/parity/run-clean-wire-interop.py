"""Replay available macOS CLI/fixture evidence; no GUI frames are archived here."""

import argparse
import base64
import contextlib
import csv
import difflib
import json
from itertools import zip_longest
from pathlib import Path
import re
import runpy
import struct
import tempfile
import time
import datetime
import os
import uuid

HERE = Path(__file__).resolve().parent
VENDOR = HERE / "vendor"
CLI_REPLAY = runpy.run_path(str(HERE / "run-clean-interop.py"))
Fixture = CLI_REPLAY["QUEUE"]["Fixture"]
WIRE = runpy.run_path(str(VENDOR / "spec/data-wire.py"))
SNAPSHOT = runpy.run_path(str(VENDOR / "spec/source/snapshot-check.py"))
PLUGIN = runpy.run_path(str(HERE / "plugin-wire.py"))
TERMINAL = "rex.data.terminal.v1"


def scrub(value, key=""):
    if key in {"reconnect_token", "ticket"}:
        return "<redacted>"
    if isinstance(value, dict):
        return {k: scrub(v, k) for k, v in value.items()}
    if isinstance(value, list):
        return [scrub(v, key) for v in value]
    if isinstance(value, str):
        return re.sub(r"\b(client|session|window|block|layer|split):[0-9a-f-]{36}",
                      r"\1:<id>", value)
    return value


class Peer:
    def __init__(self, fixture, stack):
        self.ws = WIRE["WS"](fixture.sock, "/api/control", "rex.control.v1", stack, compression=True)
        self.events = []

    def exchange(self, frame):
        self.ws.send(1, json.dumps(frame, separators=(",", ":")).encode())
        for _ in range(128):
            opcode, raw = self.ws.recv()
            if opcode != 1:
                raise ValueError(f"Expected text frame, got opcode {opcode}")
            reply = json.loads(raw)
            if reply["type"] == "event":
                self.events.append(reply)
                continue
            if reply.get("id") != frame.get("id"):
                raise ValueError("Response request ID differs")
            return reply
        raise ValueError("No correlated reply")

    def request(self, name, **payload):
        return self.exchange({"type": "request", "id": name, "method": name, "payload": payload})


def compare(rows, details, group, frame, expected, actual, scope):
    expected, actual = scrub(expected), scrub(actual)
    diff = list(difflib.unified_diff(json.dumps(expected, indent=2, sort_keys=True).splitlines(),
                                     json.dumps(actual, indent=2, sort_keys=True).splitlines(),
                                     fromfile="real", tofile="clean", lineterm=""))
    rows.append((f"wire:{group}:{frame}", group, frame, "Wire", "fail" if diff else "pass", scope, "", ""))
    details.append(dict(group=group, frame=frame, expected=expected, actual=actual, diff=diff, scope=scope))


def terminal_frames(ws, done):
    output, lengths = bytearray(), []
    for _ in range(128):
        opcode, payload = ws.recv()
        if opcode != 2:
            raise ValueError(f"Expected terminal binary data, got opcode {opcode}")
        lengths.append(len(payload))
        output.extend(payload)
        if done(output):
            return bytes(output), lengths
    raise ValueError("Terminal frame limit exceeded")


def handshake_summary(frame):
    opcode, body = frame
    result = {"opcode": opcode, "length": len(body), "type": body[:1].hex()}
    if len(body) == 2 and body[0] == 0x82:
        result["reason"] = body[1:].hex()
    return result


def metadata_shape(method, frame):
    """Compare capabilities and fields, without treating fixture identity as release identity."""
    if "payload" not in frame:
        return frame
    frame = json.loads(json.dumps(frame))
    p = frame["payload"]
    if method == "server.status":
        for field in ("instance_id", "host_id"):
            p[field] = "uuid" if uuid.UUID(p[field]) else None
        datetime.datetime.fromisoformat(p["started_at"].replace("Z", "+00:00"))
        p["started_at"] = "timestamp"
        p["pid"] = "pid" if type(p["pid"]) is int and p["pid"] > 0 else p["pid"]
        p["config"]["hash"] = "sha256" if re.fullmatch("[0-9a-f]{64}", p["config"]["hash"]) else p["config"]["hash"]
        for listener in p["listeners"]:
            if listener["transport"] == "unix":
                address, = listener["addresses"]
                assert listener["endpoint"] == "unix://" + address and address.startswith("/")
                listener.update(addresses=["<socket>"], endpoint="unix://<socket>")
    elif method == "server.version":
        assert isinstance(p["rex_version"], str) and p["rex_version"]
        p["rex_version"] = "<build version>"
        if "commit" in p:
            assert re.fullmatch("[0-9a-f]{40}", p.pop("commit"))
        if "built_at" in p:
            datetime.datetime.fromisoformat(p.pop("built_at").replace("Z", "+00:00"))
    elif method == "server.whoami":
        principal = p["principal"]
        if type(principal.get("pid")) is int and principal["pid"] > 0:
            principal["pid"] = "<peer pid>"
    return frame


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    for name in ("clean", "stable", "cli_results", "output", "diff"):
        parser.add_argument(name, type=lambda value: Path(value).resolve())
    parser.add_argument("--trace-dir", type=Path, default=Path.home() / "rex-trace")
    parser.add_argument("--ghostty-library", type=Path)
    parser.add_argument("--preview", required=True, type=Path)
    parser.add_argument("--channel", choices=("Stable", "Preview"), default="Stable",
                        help="Compare Spot against this live Rex channel")
    args = parser.parse_args()
    trace = Path(tempfile.mkdtemp(prefix="wire-", dir=args.trace_dir))
    rows, details = [], []
    status = json.loads((VENDOR / "spec/wire/status-websocket.json").read_text())
    captured = json.loads((VENDOR / "spec/wire/data-channel.json").read_text())
    operations = json.loads((VENDOR / "spec/wire/operations.json").read_text())
    expected_attach = json.loads(operations["attach-api"]["stdout"])
    stable_hello = status[">"]["frames"][0]["json"]
    preview_hello = dict(stable_hello, api_revision=57)
    resume_baselines = {}
    live_control = {}
    revision = 57 if args.channel == "Preview" else 31
    hello = preview_hello if args.channel == "Preview" else stable_hello
    copy_cli = args.preview if args.channel == "Preview" else args.stable
    copy_lengths = {}
    copy_index = 1
    for label, binary in (("Stable", args.stable), ("Preview", args.preview.resolve())):
        path = trace / {"Stable": "s", "Preview": "p"}[label]
        path.mkdir(mode=0o700)
        real = Fixture(binary, path, path / "server.log")
        with real.server(setup=False):
            with contextlib.ExitStack() as stack:
                peer = Peer(real, stack)
                welcome = peer.exchange(preview_hello if label == "Preview" else stable_hello)
                if label == args.channel == "Preview":
                    live_control["hello"] = welcome
                for method in ("server.status", "server.version", "server.whoami"):
                    actual = peer.request(method)
                    if label == args.channel:
                        live_control[method] = actual
            real.setup()
            if label == args.channel == "Preview":
                with contextlib.ExitStack() as stack:
                    peer = Peer(real, stack)
                    peer.exchange(hello)
                    expected_attach = peer.request("session.attach", session_id=real.sid)["payload"]
            evidence = CLI_REPLAY["QUEUE"]["terminal_catchup_probe"](real)
            handshakes = [call["stdout"] for call in evidence["calls"] if call["args"][0] == "ws /api/data"]
            assert handshakes == ["opcode=2 length=32 type=81"] * 2 + ["opcode=2 length=2 type=82 reason=03"], handshakes
            resume_baselines[label] = handshakes
            _, frames = WIRE["cp_exchange"](path, real.sock, copy_cli)
            copy_lengths[label] = frames[copy_index]["length"]
    print("Private Stable and Preview: partial catch-up retry returned 82 03.")

    def record(group, frame, expected, actual, scope):
        compare(rows, details, group, frame, expected, actual, scope)

    # The persisted status exchange contains decoded frames; the terminal and
    # copy traces retain summaries and omit tickets and most raw payloads.
    clean_path = trace / "c"
    clean_path.mkdir(mode=0o700)
    clean = Fixture(args.clean, clean_path, clean_path / "server.log")
    with CLI_REPLAY["server"](clean, args.clean, "--fixture-filesystem", "--config", clean.config,
                              f"--api-revision={revision}"):
        with contextlib.ExitStack() as stack:
            peer = Peer(clean, stack)
            for sent, received in zip(status[">"]["frames"], status["<"]["frames"]):
                name = sent["json"].get("method", "hello")
                actual = peer.exchange(hello if name == "hello" else sent["json"])
                if name not in live_control:
                    record("control", name, received["json"], actual, "Archived CLI frame; identifiers/tokens normalized.")
                    continue
                if name == "hello":
                    record("control", name, live_control[name], actual, "Live Preview welcome; identifiers/tokens normalized.")
                    continue
                expected = dict(live_control[name], id=received["json"]["id"])
                if name == "server.whoami":
                    assert actual["payload"]["principal"]["pid"] == os.getpid()
                record("control", name, metadata_shape(name, expected), metadata_shape(name, actual),
                       f"Matched against a fresh private {args.channel} instance with the same Unix-only listener policy. "
                       "PID, ID, socket, config digest and build-specific values are normalized only where applicable.")
                details[-1].update(archived=scrub(received["json"]), private_rex=scrub(expected), clean=scrub(actual))
        clean.setup()
        with contextlib.ExitStack() as stack:
            peer = Peer(clean, stack)
            peer.exchange(hello)
            target = {"session_id": clean.sid, "block_id": clean.block}
            attach = peer.request("session.attach", session_id=clean.sid)
            # The archive retains the CLI projection for a multi-window fixture,
            # not a raw reply for this single-window fixture.
            actual = attach.get("payload", {})
            record("attach", "response-fields",
                   [sorted(expected_attach), sorted(expected_attach["view"])],
                   [sorted(actual), sorted(actual.get("view", {}))],
                   "Compared top-level payload and view fields against the selected channel baseline.")
            ticket = peer.request("data.connect", **target, data_ref_id="terminal", subprotocol=TERMINAL)
            record("terminal", "data.connect", "ticket issued", ticket.get("error", "ticket issued"),
                   "Reconstructed ticket request from data-wire.py.")
            def open_terminal(stream_stack, hello):
                ws = WIRE["WS"](clean.sock, "/api/data", TERMINAL, stream_stack)
                ws.send(2, hello)
                return ws, ws.recv()

            def write(text):
                return peer.request("com.superlogical.terminal.write", **target, args={"data": text})

            def resume(token, offset):
                return b"\x02" + token + struct.pack("<Q", offset)

            with contextlib.ExitStack() as stream_stack:
                terminal, first = open_terminal(stream_stack, b"\x01" + base64.urlsafe_b64decode(ticket["payload"]["ticket"] + "=="))
                welcome = first[1]
                grace, nonce = struct.unpack_from("<IQ", welcome, 20)
                apc = re.compile(rb"\x1b_rex1;" + str(nonce).encode() + rb";([^\x1b]+)\x1b\\")
                record("terminal", "WELCOME", {"opcode": 2, "length": 32, "type": "81", "grace_ms": 60000,
                                                "reserved": "000000", "nonce_nonzero": True},
                       dict(handshake_summary(first), grace_ms=grace, reserved=welcome[17:20].hex(),
                            nonce_nonzero=bool(nonce)), "Recorded WELCOME; random fields not retained.")
                initial, lengths = terminal_frames(terminal, apc.search)
                decoded = SNAPSHOT["decode"](initial)
                end = decoded["snapshot_bytes"]
                initial_control = json.loads(apc.match(initial, end)[1])
                record("terminal", "initial-snapshot", captured["initial_output"]["magic"], initial[:8].decode(),
                       "Decoded format 1, verified all CRC32C records through FINISH and located the following resize APC.")
                if args.ghostty_library:
                    decoder = runpy.run_path(str(HERE.parents[1] / "server/internal/session/ghostty-decode.py"))
                    decoder["decode"](str(args.ghostty_library.resolve()), initial[:end])
                    print("Upstream libghostty decoder reached FINISH on clean snapshot.")
                record("terminal", "initial-APC", captured["initial_output"]["control"], initial_control,
                       "Decoded initial resize APC with matching WELCOME nonce.")
                # Both captured resize records have two-digit dimensions and the same nonce.
                expected_snapshot_length = sum(captured["initial_output"]["frame_bytes"]) - sum(captured["resize"]["server_frame_bytes"])
                record("terminal", "initial-frame-lengths", expected_snapshot_length, end,
                       "Compared snapshot byte count after subtracting the nonce-bearing APC, whose decimal nonce length varies.")
                details[-1]["wire_lengths"] = {"archived": captured["initial_output"]["frame_bytes"], "clean": lengths}

                terminal.send(2, bytes.fromhex(captured["input_and_output"]["binary_client_payload_hex"]))
                text = captured["input_and_output"]["control_write"]
                record("input", "write-response", {"bytes_written": len(text.encode())}, write(text).get("payload"),
                       "Replayed recorded control input.")
                expected = bytes.fromhex(captured["input_and_output"]["server_hex"])
                output, lengths = terminal_frames(terminal, lambda data: expected[-len(expected)//2:] in data and len(data) >= len(expected))
                record("terminal", "input-output", captured["input_and_output"]["server_hex"], output.hex(),
                       f"Compared concatenated decoded binary frames; real/clean frame lengths "
                       f"{captured['input_and_output']['server_frame_bytes']}/{lengths}.")
                grid = captured["resize"]["reported_grid"]
                resize = peer.request("com.superlogical.terminal.resize", **target,
                                      args={key: grid[key] for key in ("columns", "rows")})
                record("resize", "response", {}, resize.get("payload"), "Replayed the captured resize.")
                size = peer.request("com.superlogical.terminal.size", **target, args={})
                actual_size = size["payload"]
                desired, = actual_size["desired"]
                assert desired["client_id"] == attach["payload"]["client_id"]
                for sample in (grid, actual_size):
                    for entry in sample["desired"]:
                        datetime.datetime.fromisoformat(entry["updated_at"].replace("Z", "+00:00"))
                        entry["updated_at"] = "<timestamp>"
                record("resize", "size", grid, actual_size, "Compared full grid, requester ID linkage and timestamp type.")
                resize_bytes, lengths = terminal_frames(terminal, apc.search)
                record("terminal", "binary-input", "ignored",
                       "ignored" if b"REX_IGNORED_DATA" not in output + resize_bytes else "not ignored",
                       "Negative marker absent across PTY output and following resize.")
                record("terminal", "resize-APC", captured["resize"]["server_control"], json.loads(apc.search(resize_bytes)[1]),
                       f"Compared APC JSON and verified nonce; real/clean frame lengths {captured['resize']['server_frame_bytes']}/{lengths}.")
                offset = len(initial) + len(output) + len(resize_bytes)

            time.sleep(.1)
            marker = b"queue-catchup-second"
            write(marker.decode() + "\r")
            with contextlib.ExitStack() as stream_stack:
                terminal, second = open_terminal(stream_stack, resume(welcome[1:17], offset))
                record("resume", "first-reply", {"opcode": 2, "length": 32, "type": "81"}, handshake_summary(second),
                       "Recorded Stable catch-up acceptance; compare reply framing.")
                backlog, _ = terminal_frames(terminal, lambda data: data.count(marker) >= 2 and data.endswith(b"\r\n"))
                record("resume", "first-backlog", ((marker + b"\r\n") * 2).hex(), backlog.hex(),
                       "Expected bytes from the queue catch-up probe's synthetic input.")
                rotated = second[1][1:17]
                assert rotated != welcome[1:17] and second[1][24:] == welcome[24:]
            time.sleep(.1)
            final = b"queue-catchup-final"
            write(final.decode() + "\r")
            consumed = len(marker) // 2
            with contextlib.ExitStack() as stream_stack:
                _, third = open_terminal(stream_stack, resume(rotated, offset + consumed))
                record("resume", "second-reply", {"opcode": 2, "length": 2, "type": "82", "reason": "03"}, handshake_summary(third),
                       "Both fresh private real servers rejected this partial catch-up retry.")
                details[-1]["private_baselines"] = resume_baselines
            with contextlib.ExitStack() as stream_stack:
                _, gap = open_terminal(stream_stack, resume(rotated, offset + len(backlog) + 1))
                record("resume", "unavailable-offset", {"opcode": 2, "length": 2, "type": "82", "reason": "05"}, handshake_summary(gap),
                       "Private Preview separately returned 05 at sent offset + 1.")
            with contextlib.ExitStack() as stream_stack:
                terminal, last = open_terminal(stream_stack, resume(rotated, offset + len(backlog)))
                assert handshake_summary(last) == {"opcode": 2, "length": 32, "type": "81"}
                replay, _ = terminal_frames(terminal, lambda data: data.count(final) >= 2 and data.endswith(b"\r\n"))
                assert replay == (final + b"\r\n") * 2
                print("Exact catch-up boundary resumed and replayed subsequent PTY output.")

        try:
            _, frames = WIRE["cp_exchange"](clean_path, clean.sock, copy_cli)
        except (AssertionError, ValueError) as error:
            frames = []
            record("copy", "file-content", "byte-identical", None,
                   f"Copied CLI could not complete same synthetic upload: {str(error).strip()}")
        else:
            record("copy", "file-content", "byte-identical", "byte-identical",
                   f"Fresh {args.channel} CLI traffic; verified destination against the original synthetic file.")
        for index, (expected, actual) in enumerate(zip_longest_frames(captured["file_transport_frames"], frames), 1):
            if index == 2 and expected and actual:
                record("copy", str(index), dict(expected, length="<variable>"), dict(actual, length="<variable>"),
                       "Compressed client frame shape; length varies even on real servers. File payload was verified separately.")
                details[-1]["wire_lengths"] = {"archived": expected["length"], "clean": actual["length"], **copy_lengths}
                continue
            record("copy", str(index), expected, actual,
                   "Compared recorded direction, opcode, length and safe prefix; raw upload bytes not archived.")

    if args.channel == "Preview":
        probe = PLUGIN["probe"]
        rex = probe(args.preview, trace / "rp", Peer, WIRE["WS"], args.ghostty_library)
        spot = probe(args.clean, trace / "sp", Peer, WIRE["WS"], args.ghostty_library, spot=True)
        for key in sorted(rex.keys() | spot.keys()):
            record("plugin", key, rex.get(key), spot.get(key),
                   "Private sample plugin; dynamic identifiers, stream IDs, revision baseline and async reply sequence relative to delivered events.")

    with args.cli_results.open(newline="") as src, args.output.open("w", newline="") as dst:
        reader, writer = csv.reader(src, delimiter="\t"), csv.writer(dst, delimiter="\t", lineterminator="\n")
        header = next(reader)
        writer.writerow(header)
        writer.writerows(row for row in reader if row[3] != "Wire")
        writer.writerows((*row, *("" for _ in header[len(row):])) for row in rows)
    args.diff.write_text(json.dumps(details, indent=2) + "\n")
    print(f"Wire comparisons: {sum(row[4] == 'pass' for row in rows)} pass, "
          f"{sum(row[4] == 'fail' for row in rows)} fail; {args.diff}")


def zip_longest_frames(expected, actual):
    # Compare positions within each direction so an absent frame cannot shift
    # the other direction's alignment.
    for direction in ("client", "server"):
        left = (frame for frame in expected if frame["direction"] == direction)
        right = (frame for frame in actual if frame["direction"] == direction)
        yield from zip_longest(left, right)


if __name__ == "__main__":
    main()
