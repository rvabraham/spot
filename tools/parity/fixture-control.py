"""Minimal WebSocket control peer for local, private Rex queue fixtures."""
import base64
import contextlib
import json
import os
import socket
import struct
import time


def redact_tickets(value):
    if isinstance(value, dict):
        return {key: "<redacted>" if key == "ticket" else redact_tickets(item)
                for key, item in value.items()}
    if isinstance(value, list):
        return [redact_tickets(item) for item in value]
    return value


@contextlib.contextmanager
def control_stream(fixture):
    if hasattr(fixture, "control_stream"):
        with fixture.control_stream() as stream:
            yield stream
        return
    with socket.socket(socket.AF_UNIX) as stream:
        stream.settimeout(getattr(fixture, "request_timeout", 2))
        stream.connect(str(fixture.sock))
        yield stream


class Control:
    @contextlib.contextmanager
    def connect(self, fixture, *, origin=None, api_revision=31, hello_fields=None):
        self.sequence = 0
        self.pending = []
        with control_stream(fixture) as self.sock:
            key = base64.b64encode(os.urandom(16)).decode()
            origin_header = f"Origin: {origin}\r\n" if origin else ""
            self.sock.sendall((
                "GET /api/control HTTP/1.1\r\nHost: rex\r\nConnection: Upgrade\r\n"
                "Upgrade: websocket\r\nSec-WebSocket-Version: 13\r\n"
                "Sec-WebSocket-Protocol: rex.control.v1\r\n"
                f"{origin_header}Sec-WebSocket-Key: {key}\r\n\r\n"
            ).encode())
            with self.sock.makefile("rb") as self.reader:
                first = self.reader.readline()
                if not first.startswith(b"HTTP/1.1 101 "):
                    raise ValueError(first)
                for line in self.reader:
                    if line == b"\r\n":
                        break
                self.send({**(hello_fields or {}), "type": "hello", "api_revision": api_revision})
                welcome = self.read()
                if welcome.get("type") != "welcome":
                    raise ValueError("Expected control welcome")
                self.client_id = welcome["client"]["id"]
                self.welcome = welcome
                self.fixture = fixture
                yield self

    def send(self, value, *, chunk_size=None, interval=0):
        data = json.dumps(value).encode()
        mask = os.urandom(4)
        size = len(data)
        if size < 126:
            header = bytes([129, 128 + size])
        elif size < 65536:
            header = b"\x81\xfe" + struct.pack("!H", size)
        else:
            header = b"\x81\xff" + struct.pack("!Q", size)
        frame = header + mask + bytes(x ^ mask[i % 4] for i, x in enumerate(data))
        if chunk_size is None:
            self.sock.sendall(frame)
        else:
            for offset in range(0, len(frame), chunk_size):
                if offset:
                    time.sleep(interval)
                self.sock.sendall(frame[offset:offset + chunk_size])

    def read(self):
        start = self.reader.read(2)
        if not start:
            raise EOFError("Control stream ended")
        opcode, size = start
        if opcode != 129 or size & 128:
            raise ValueError("Expected an unmasked final text frame")
        if size == 126:
            size, = struct.unpack("!H", self.reader.read(2))
        elif size == 127:
            size, = struct.unpack("!Q", self.reader.read(8))
        if size > 1048576:
            raise ValueError("Control frame too large")
        return json.loads(self.reader.read(size))

    def call(self, method, **args):
        return self.receive(self.request(method, **args), method, args)

    def request(self, method, **args):
        self.sequence += 1
        v = {"type": "request", "id": f"queue-{self.sequence}", "method": method}
        if args:
            v["payload"] = args
        self.send(v)
        return v["id"]

    def receive(self, request_id, method, args):
        while True:
            received = self.read()
            if received.get("id") == request_id:
                break
            self.pending.append(received)
        ok = received.get("type") == "response" and not received.get("error")
        payload = received.get("payload", {})
        recorded = redact_tickets(payload)
        self.fixture.calls.append(dict(args=["control", method, args], exit=0 if ok else 1,
                                       stdout=json.dumps(recorded) if ok else "",
                                       stderr="" if ok else json.dumps(received)))
        return payload if ok else None

    def await_event(self, kind, predicate, *, timeout=None):
        def match(item):
            if item.get("type") != "event":
                return False
            event = item["payload"]
            if event.get("type") == "session_event":
                event = event["payload"]["event"]
            return event.get("type") == kind and predicate(event["payload"])
        previous_timeout = self.sock.gettimeout() if timeout is not None else None
        deadline = time.monotonic() + timeout if timeout is not None else None
        try:
            while True:
                if deadline is not None:
                    remaining = deadline - time.monotonic()
                    if remaining <= 0:
                        return False
                    self.sock.settimeout(remaining)
                item = self.pending.pop(0) if self.pending else self.read()
                if match(item):
                    self.fixture.calls.append(dict(args=["control-event", kind], exit=0,
                                                   stdout=json.dumps(item), stderr=""))
                    return True
        except (socket.timeout, TimeoutError, EOFError):
            return False
        finally:
            if deadline is not None:
                self.sock.settimeout(previous_timeout)
