"""Isolated Preview plugin lifecycle and stream probes."""

import base64
import contextlib
from datetime import datetime
import json
import os
from pathlib import Path
import socket
import struct
import subprocess
import sys
import time
from types import SimpleNamespace


def sample(trace):
    rfd, wfd = map(int, os.environ["REX_PLUGIN_PIPES"].split(","))
    with os.fdopen(rfd) as source, os.fdopen(wfd, "w", buffering=1) as sink, trace.open("a", buffering=1) as log:
        streams = {}
        for line in source:
            msg = json.loads(line)
            kind = msg["type"]
            if kind in {"block.event", "data.input_end", "data.cancel"}:
                print(json.dumps(msg), file=log)
            reply = {"type": "reply", "id": msg.get("id"), "result": {}}
            if kind == "hello":
                endpoint = msg["data_endpoint"]
                reply = {"type": "welcome", "api_revision": 57, "version": "wire",
                         "creators": [{"name": "wire.sample", "title": "Sample", "description": "Wire probe",
                                       "data_streams": True, "flavors": [{"name": "sample", "title": "Sample",
                                       "description": "Wire probe", "data_streams": True}]}]}
            elif kind == "block.snapshot":
                (Path(msg["dir"]) / "snapshot").write_text("sample")
            elif kind == "block.restore":
                assert (Path(msg["dir"]) / "snapshot").read_text() == "sample"
            elif kind == "data.open":
                stream = socket.socket(socket.AF_UNIX)
                stream.settimeout(3)
                stream.connect(endpoint)
                stream.sendall(b"\x01" + base64.urlsafe_b64decode(msg["token"] + "==") + b"ready")
                streams[msg["stream_id"]] = (stream, msg["ref"])
            elif kind == "data.input_end" and not msg.get("lost"):
                stream, ref = streams[msg["stream_id"]]
                assert stream.recv(5, socket.MSG_WAITALL) == b"input"
                if ref == "cancel":
                    continue
                stream.sendall(b"done")
                for event in ("data.output_end", "data.close"):
                    print(json.dumps({"type": event, "block_id": msg["block_id"],
                                      "stream_id": msg["stream_id"], "count": 9}), file=sink)
            elif kind == "data.cancel":
                stream, _ = streams.pop(msg["stream_id"])
                stream.close()
            elif kind == "shutdown":
                return
            if kind == "hello" or msg.get("id") is not None:
                print(json.dumps(reply), file=sink)


def wait_for(predicate):
    for _ in range(100):
        result = predicate()
        if result:
            return result
        time.sleep(.03)
    raise TimeoutError("Private plugin wire probe timed out")


def probe(binary, root, peer_class, ws, ghostty_library, spot=False):
    root.mkdir(mode=0o700)
    sock, config, trace = (root / name for name in ("s", "init.lua", "plugin.jsonl"))
    (root / "state").mkdir(mode=0o700)
    command = ",".join(map(json.dumps, [sys.executable, str(Path(__file__).resolve()), str(trace)]))
    config.write_text(f'rex.plugin({{name="wire.sample", command={{{command}}}}})\n')
    env = {**os.environ, **dict.fromkeys(("HOME", "XDG_CONFIG_HOME", "XDG_STATE_HOME",
                                        "XDG_RUNTIME_DIR", "REX_RUNTIME_DIR"), str(root))}
    if ghostty_library is not None:
        env["DYLD_LIBRARY_PATH" if sys.platform == "darwin" else "LD_LIBRARY_PATH"] = str(
            ghostty_library if ghostty_library.is_dir() else ghostty_library.parent)
    args = [binary, "server", "run", "--listen", f"unix://{sock}", "--config", config, "--state-dir", root / "state"]
    if spot:
        args.append("--api-revision=57")
    with (root / "server.log").open("w") as log, subprocess.Popen(args, cwd=root, env=env, stdout=log, stderr=log) as child:
        try:
            wait_for(sock.is_socket)
            if sys.platform == "darwin":
                with socket.socket(socket.AF_UNIX) as conn:
                    conn.connect(str(sock))
                    assert struct.unpack("i", conn.getsockopt(0, 2, 4))[0] == child.pid
            with contextlib.ExitStack() as stack:
                peer = peer_class(SimpleNamespace(sock=sock), stack)
                peer.ws.c.settimeout(4)
                peer.exchange({"type": "hello", "api_revision": 57})
                wait_for(lambda: any(creator["name"] == "wire.sample"
                                     for creator in peer.request("block_creator.list")["payload"]["creators"]))
                created = peer.request("session.create", initial_windows=[
                    {"layout": {"block": {"flavor": "wire.sample.sample"}}}])["payload"]
                session = created["session_id"]
                block = created["initial_windows"][0]["block_ids"][0]
                ids = {"session_id": session, "block_id": block}
                attached = peer.request("session.attach", session_id=session)["payload"]
                revision = attached["view"]["revision"]
                while not peer.events:
                    _, event = peer.ws.recv()
                    peer.events.append(json.loads(event))
                connected = peer.events[-1]["payload"]["payload"]["event"]["payload"]
                datetime.fromisoformat(connected["connected_at"])
                connected["connected_at"] = "<timestamp>"
                input_event = peer.request("block.event", **ids,
                                           event={"type": "paste", "payload": {"text": "sample"}})

                def messages():
                    return [json.loads(line) for line in trace.read_text().splitlines()] if trace.exists() else []

                def events(kind):
                    return [message for message in messages() if message["type"] == kind]

                def stream(ref):
                    ticket = peer.request("data.connect", **ids, data_ref_id=ref,
                                          subprotocol="rex.bytes.v1")["payload"]["ticket"]
                    data = ws(sock, "/api/data", "rex.bytes.v1", stack)
                    data.c.settimeout(3)
                    data.send(2, b"\x01" + base64.urlsafe_b64decode(ticket + "=="))
                    opcode, handshake = data.recv()
                    return data, (opcode, len(handshake), handshake[0]), data.recv()

                result = {"input-reply": input_event, "events-on-attach": list(peer.events)}
                initial = wait_for(lambda: [msg for msg in events("block.event")
                                            if msg["event"]["type"] == "paste"])
                result["initial-block-events"] = events("block.event")
                assert len(initial) == 1

                data, handshake, ready = stream("sample")
                data.send(2, b"input")
                data.send(2, b"")
                result["graceful-stream"] = [handshake, [ready[0], ready[1].decode()]]
                for _ in range(2):
                    opcode, payload = data.recv()
                    result["graceful-stream"].append([opcode, payload.decode()])
                data.send(8, b"\x03\xe8")
                wait_for(lambda: events("data.cancel"))

                data, handshake, ready = stream("cancel")
                data.send(2, b"input")
                data.send(2, b"")
                wait_for(lambda: len(events("data.input_end")) == 2)
                data.send(8, b"\x03\xe8")
                wait_for(lambda: len(events("data.cancel")) == 2)
                result["cancel-stream"] = [handshake, [ready[0], ready[1].decode()]]
                result["stream-messages"] = []
                stream_ids = {}
                for event in messages():
                    if event["type"] in {"data.input_end", "data.cancel"}:
                        event["stream_id"] = stream_ids.setdefault(event["stream_id"], len(stream_ids) + 1)
                        result["stream-messages"].append(event)

                peer.request("session.attach_all", event_scope="all")
                peer.events.clear()
                restart = peer.exchange({"type": "request", "id": "server.plugin_restart",
                    "method": "server.plugin_restart", "payload": {"name": "wire.sample"}})
                result["restart-reply"] = restart
                result["restart-reply"]["seq"] = restart["seq"] == (
                    peer.events[-1]["seq"] if peer.events else input_event["seq"])
                while not any(e["payload"]["type"] == "block_creators_changed" for e in peer.events):
                    _, frame = peer.ws.recv()
                    peer.events.append(json.loads(frame))
                lifecycle = []
                for e in peer.events:
                    payload = e["payload"]
                    if payload["type"] == "session_event":
                        target = payload["payload"]
                        if target["session_id"] != session:
                            continue
                        event = target["event"]
                        if event["type"] == "session_view_changed":
                            event["payload"]["revision"] -= revision
                        lifecycle.append(e)
                    else:
                        lifecycle.append(e)
                result["restart-events"] = lifecycle
                def restored():
                    tail = events("block.event")[len(result["initial-block-events"]):]
                    return tail if len(tail) >= 2 else None

                result["restored-block-events"] = wait_for(restored)
                return result
        finally:
            if child.poll() is None:
                child.terminate()
                child.wait(timeout=10)


if __name__ == "__main__":
    sample(Path(sys.argv[1]))
