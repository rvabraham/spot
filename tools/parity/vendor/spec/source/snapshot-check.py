"""Decode the complete snapshot record envelope from a disposable Rex terminal."""
import contextlib
import hashlib
import json
from pathlib import Path
import re
import struct
import time
from base64 import urlsafe_b64decode

from runpy import run_path

WS = run_path(str(Path(__file__).resolve().parents[1] / "data-wire.py"))["WS"]
TAGS = dict(enumerate(("TERMINAL", "SCREEN", "PAGE", "HISTORY", "READY", "FINISH",
                       "CONTINUATION", "KITTY_STORAGE", "KITTY_PAYLOAD", "KITTY_PLACEMENTS"), 1))


def crc32c(data):
    crc = 0xffffffff
    for b in data:
        crc ^= b
        for _ in range(8):
            crc = (crc >> 1) ^ (0x82f63b78 if crc & 1 else 0)
    return crc ^ 0xffffffff


def decode(data):
    if data[:10] != b"GHOSTSNP\x01\x00":
        raise ValueError(f"Unexpected snapshot envelope: {data[:10].hex()}")
    offset = 10
    records = []
    while True:
        tag, length, checksum = struct.unpack_from("<HII", data, offset)
        end = offset + 10 + length
        payload = data[offset + 10:end]
        if end > len(data) or crc32c(data[offset:offset + 6] + payload) != checksum:
            raise ValueError(f"Invalid extent or CRC at {offset}")
        records.append({"tag": TAGS[tag], "offset": offset, "payload_bytes": length, "crc32c": f"{checksum:08x}"})
        if tag in (5, 6) and length:
            raise ValueError("Nonempty checkpoint")
        if tag == 6:
            break
        offset = end
    names = [rec["tag"] for rec in records]
    if (names[0] != "TERMINAL" or names.count("TERMINAL") != 1 or names.count("READY") != 1
            or names[names.index("READY") - 1] != "CONTINUATION"
            or "SCREEN" not in names[:names.index("READY")] or "HISTORY" not in names[names.index("READY"):]):
        raise ValueError(f"Unexpected phase ordering: {names}")
    columns, rows = struct.unpack_from("<HH", data, 20)
    return {"version": 1, "columns": columns, "rows": rows, "snapshot_bytes": end,
            "sha256": hashlib.sha256(data[:end]).hexdigest(), "records": records,
            "post_snapshot_bytes": len(data) - end}


def capture(styled=False):
    from isolated import fixture, result

    with fixture() as (work, sock, call), contextlib.ExitStack() as resources:
        command = ("/bin/sh", "-c", r"""while [ ! -e go ]; do sleep .05; done
i=0; while [ "$i" -lt 2000 ]; do printf 'history-%04d\n' "$i"; i=$((i+1)); done
printf '\033[1;38;2;17;34;51mSTYLE\033[0m 世界 é\n'
exec /bin/cat""") if styled else ("/bin/cat",)
        created = result(call("new", "snapshot-fixture", "--cwd", str(work), "--shell=none", "--json", "--", *command))
        session = created["session_id"]
        block = created["initial_windows"][0]["block_ids"][0]
        ctrl = WS(sock, "/api/control", "rex.control.v1", resources)
        ctrl.send(1, b'{"type":"hello","api_revision":31}')
        assert json.loads(ctrl.recv()[1])["type"] == "welcome"
        ctrl.request("session.attach", {"session_id": session})

        def terminal(method, **args):
            return ctrl.request("com.superlogical.terminal." + method,
                                {"session_id": session, "block_id": block, "args": args})

        terminal("resize", columns=52, rows=14)
        marker = "STYLE" if styled else "snapshot-079"
        if styled:
            (work / "go").touch()
        else:
            terminal("write", data="".join(f"snapshot-{i:03}\r" for i in range(80)))
        for _ in range(100):
            if styled:
                visible = call("capture", "-s", session, "--trim")
                if visible.returncode == 0 and marker in visible.stdout:
                    break
                time.sleep(.02)
                continue
            formatted = terminal("format", format="text", trim=True, max_bytes=32)
            screen = terminal("blob_read", id=formatted["id"])["data"] if "id" in formatted else ""
            if marker in screen:
                break
        else:
            raise AssertionError("Terminal did not draw fixture")
        ticket = ctrl.request("data.connect", {"session_id": session, "block_id": block,
                                              "data_ref_id": "terminal", "subprotocol": "rex.data.terminal.v1"})
        data = WS(sock, "/api/data", "rex.data.terminal.v1", resources)
        data.send(2, b"\x01" + urlsafe_b64decode(ticket["ticket"] + "===="))
        op, welcome = data.recv()
        assert op == 2 and len(welcome) == 32 and welcome[0] == 0x81
        nonce, = struct.unpack_from("<Q", welcome, 24)
        apc = re.compile(rb"\x1b_rex1;" + str(nonce).encode() + rb";(.*?)\x1b\\", re.S)
        stream = bytearray()
        for _ in range(128):
            op, body = data.recv()
            assert op == 2
            stream.extend(body)
            if apc.search(stream):
                break
        else:
            raise AssertionError("No post-snapshot resize event")
        evidence = decode(stream)
        assert (evidence["columns"], evidence["rows"]) == (52, 14)
        end = evidence["snapshot_bytes"]
        assert apc.match(stream, end) and json.loads(apc.match(stream, end)[1])["type"] == "resize"
        evidence["first_trailing_record"] = "Rex resize APC"
        return bytes(stream), evidence


def main():
    _, evidence = capture()
    target = Path(__file__).with_name("snapshot-records.json")
    target.write_text(json.dumps(evidence, indent=2) + "\n")
    print(f"GHOSTSNP v1: {evidence['snapshot_bytes']} bytes, "
          f"{len(evidence['records'])} CRC32C-valid records through FINISH, 52x14, next record Rex resize APC.")


if __name__ == "__main__":
    main()
