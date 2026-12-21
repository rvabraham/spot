import base64
import contextlib
import hashlib
import json
import os
import re
import socket
import socketserver
import struct
import subprocess
import threading
import zlib


def packets(data):
    while len(data) >= 2:
        a, b = data[:2]
        n, h = b & 127, 2
        if n >= 126:
            ext = 2 if n == 126 else 8
            n, h = int.from_bytes(data[2:2+ext], "big"), 2+ext
        key = data[h:h+4] if b & 128 else b""
        h += len(key)
        if len(data) < h+n:
            break
        payload, data = data[h:h+n], data[h+n:]
        if key:
            payload = bytes(x ^ key[i%4] for i,x in enumerate(payload))
        yield a & 15, payload


def packet(opcode, data):
    n = len(data)
    length = bytes([n | 128]) if n < 126 else bytes([254])+struct.pack(">H",n)
    key = os.urandom(4)
    return bytes([128 | opcode])+length+key+bytes(x ^ key[i%4] for i,x in enumerate(data))


class WS:
    def __init__(self, sock, route, protocol, stack, *, compression=False, receive_buffer=None):
        self.c = stack.enter_context(socket.socket(socket.AF_UNIX))
        self.c.settimeout(2)
        if receive_buffer is not None:
            self.c.setsockopt(socket.SOL_SOCKET, socket.SO_RCVBUF, receive_buffer)
        self.c.connect(str(sock))
        self.reader = stack.enter_context(self.c.makefile("rb"))
        key = base64.b64encode(os.urandom(16)).decode()
        extensions = ("Sec-WebSocket-Extensions: permessage-deflate; server_no_context_takeover; "
                      "client_no_context_takeover\r\n") if compression else ""
        self.c.sendall((f"GET {route} HTTP/1.1\r\nHost: rex\r\nUpgrade: websocket\r\nConnection: Upgrade\r\n"
                        f"Sec-WebSocket-Version: 13\r\nSec-WebSocket-Key: {key}\r\n"
                        f"Sec-WebSocket-Protocol: {protocol}\r\n{extensions}\r\n").encode())
        self.status = self.reader.readline().decode().strip()
        headers = {}
        for line in iter(self.reader.readline,b"\r\n"):
            if not line:
                raise EOFError(self.status)
            k,v = line.decode().split(":",1)
            headers[k.lower()] = v.strip()
        want = base64.b64encode(hashlib.sha1((key+"258EAFA5-E914-47DA-95CA-C5AB0DC85B11").encode()).digest()).decode()
        assert " 101 " in self.status and headers["sec-websocket-accept"] == want, self.status
        assert headers["sec-websocket-protocol"] == protocol
        self.extensions = headers.get("sec-websocket-extensions", "")
        self.wire_bytes = self.compressed_messages = 0
        self.inflater = zlib.decompressobj(-zlib.MAX_WBITS)
        self.n = 0

    def send(self, opcode, payload):
        self.c.sendall(packet(opcode,payload))

    def recv(self):
        head = self.reader.read(2)
        if not head:
            raise EOFError("WS closed")
        a,n = head
        assert not n & 128 and a & 128 and not a & 48
        ext = 2 if n==126 else 8 if n==127 else 0
        n = int.from_bytes(self.reader.read(ext),"big") if ext else n
        assert n <= 256*1024
        payload = self.reader.read(n)
        self.wire_bytes += 2 + ext + n
        if a & 64:
            assert "permessage-deflate" in self.extensions and a & 15 in (1, 2)
            self.compressed_messages += 1
            payload = self.inflater.decompress(payload + b"\x00\x00\xff\xff")
            if "server_no_context_takeover" in self.extensions:
                self.inflater = zlib.decompressobj(-zlib.MAX_WBITS)
        return a & 15,payload

    def request(self, method, args):
        self.n += 1
        id_ = f"spec-{self.n}"
        self.send(1,json.dumps({"type":"request","id":id_,"method":method,"payload":args}).encode())
        while True:
            kind, payload = self.recv()
            assert kind==1
            value=json.loads(payload)
            if value.get("id")==id_:
                if "error" in value:
                    raise ValueError(value["error"].get("code","unknown"))
                return value["payload"]


def cp_exchange(path, sock, cli=None):
    if cli is None:
        from inventory import CLI
        cli = CLI

    streams=[]
    class Handler(socketserver.BaseRequestHandler):
        def handle(self):
            stream = (bytearray(),bytearray())
            streams.append(stream)
            with socket.socket(socket.AF_UNIX) as upstream:
                upstream.connect(str(sock))
                def pipe(source,dest,buffer):
                    try:
                        while data := source.recv(65536):
                            buffer.extend(data)
                            dest.sendall(data)
                    except OSError:
                        pass
                    with contextlib.suppress(OSError):
                        dest.shutdown(socket.SHUT_WR)
                t=threading.Thread(target=pipe,args=(self.request,upstream,stream[0]),daemon=True)
                t.start()
                pipe(upstream,self.request,stream[1])
                t.join(3)
    proxy=path/"p"
    with socketserver.ThreadingUnixStreamServer(str(proxy),Handler) as server:
        th=threading.Thread(target=server.serve_forever,daemon=True)
        th.start()
        source = path/"source"
        source.write_text("REX_SPEC_FILE\n")
        try:
            args=[cli,"-S","unix://"+str(proxy),"--autostart=false","--timeout","3s",
                  "cp",source,":"+str(path/"copy")]
            cp=subprocess.run(args,cwd=path,env={"HOME":str(path/"home"),"PATH":"/usr/bin:/bin"},
                              capture_output=True,text=True,timeout=6)
            assert cp.returncode==0, cp.stderr
            assert (path/"copy").read_bytes()==source.read_bytes()
        finally:
            server.shutdown()
            th.join()
    for req,reply in streams:
        if not req.startswith(b"GET /api/data "):
            continue
        outgoing=list(packets(bytes(req).split(b"\r\n\r\n",1)[1]))
        incoming=list(packets(bytes(reply).split(b"\r\n\r\n",1)[1]))
        assert outgoing[0][0]==2 and incoming[0][0]==2
        return outgoing[0][1], [
            {"direction":direction,"opcode":op,"length":len(data),
             "prefix":data[:1].hex(),"redacted":i==0}
            for direction, frames in (("client",outgoing),("server",incoming))
            for i,(op,data) in enumerate(frames)]
    raise ValueError("No data connection in fixture trace")


def main():
    from isolated import ROOT, fixture, result, terminal

    with fixture() as (path,sock,call),contextlib.ExitStack() as stack:
        created=result(call("new","wire-fixture","--shell=none","--json","--","/bin/cat"))
        hello,cp = cp_exchange(path,sock)
        print("File-transfer WS samples:",[(x["direction"],x["opcode"],x["length"],x["prefix"]) for x in cp])
        session=created["session_id"]
        block=created["initial_windows"][0]["block_ids"][0]
        ws=WS(sock,"/api/control","rex.control.v1",stack)
        ws.send(1,b'{"type":"hello","api_revision":31}')
        assert json.loads(ws.recv()[1])["type"]=="welcome"
        ws.request("session.attach",{"session_id":session})
        out={"file_transport_frames":cp}
        # Handle the terminal ticket without printing or persisting it.
        args={"session_id":session,"block_id":block,"data_ref_id":"terminal","subprotocol":"rex.data.terminal.v1"}
        ticket=ws.request("data.connect",args)
        raw=base64.urlsafe_b64decode(ticket["ticket"]+"====")
        out["terminal_ticket_length"]=len(raw)
        assert len(raw)==16 and hello[:1]==b"\x01"
        data=WS(sock,"/api/data","rex.data.terminal.v1",stack)
        data.send(2,hello[:1]+raw)
        opcode,welcome=data.recv()
        assert opcode==2 and len(welcome)==32 and welcome[:1]==b"\x81"
        assert welcome[17:20]==bytes(3)
        grace, nonce=struct.unpack_from("<IQ",welcome,20)
        assert nonce
        out["terminal_handshake"]={"hello_bytes":17,"welcome_bytes":32,"resume_grace_ms":grace}

        apc=re.compile(rb"\x1b_rex1;"+str(nonce).encode()+rb";(.*?)\x1b\\",re.DOTALL)
        payload=b""
        frames=[]
        def read_until(predicate):
            nonlocal payload
            for _ in range(128):
                op,chunk=data.recv()
                assert op==2
                frames.append(len(chunk))
                payload+=chunk
                if predicate(payload):
                    return
            raise AssertionError("Expected stream record did not arrive")
        read_until(apc.search)
        assert payload.startswith(b"GHOSTSNP")
        out["initial_output"]={"magic":payload[:8].decode(),"frame_bytes":frames.copy(),
                               "control":json.loads(apc.search(payload)[1])}
        assert out["initial_output"]["control"]["type"]=="resize"
        frames.clear()
        payload=b""
        ignored=b"REX_IGNORED_DATA"
        marker="REX_SPEC_SCROLL"
        data.send(2,ignored+b"\r")
        def control(method,**args):
            return ws.request("com.superlogical.terminal."+method,
                              {"session_id":session,"block_id":block,"args":args})
        control("write",data=marker+"\r")
        read_until(lambda p: p.count(marker.encode())>=2)
        out["input_and_output"]={"binary_client_payload_hex":(ignored+b"\r").hex(),
                                 "control_write":marker+"\r","server_hex":payload.hex(),
                                 "server_frame_bytes":frames.copy()}
        assert ignored not in payload
        frames.clear()
        payload=b""
        control("resize",columns=52,rows=14)
        read_until(apc.search)
        resize=json.loads(apc.search(payload)[1])
        assert (resize["type"],resize["cols"],resize["rows"])==("resize",52,14)
        out["resize"]={"server_control":resize,"server_frame_bytes":frames.copy(),
                       "reported_grid":control("size")}
        control("write",data="".join(f"history-{i:03}\r" for i in range(60)))
        read_until(lambda p:p.count(b"history-059")>=2)
        scroll=control("format",format="text",trim=True,max_bytes=32)
        assert "id" in scroll
        read=control("blob_read",id=scroll["id"])
        assert "history-000" in read["data"] and "history-059" in read["data"] and read["eof"]
        out["scrollback_control"]={"format":scroll,"blob_read":read}
        (ROOT/"wire"/"data-channel.json").write_text(json.dumps(out,indent=2)+"\n")
        print(f"Terminal data: binary HELLO/WELCOME, initial {out['initial_output']['magic']} and resize,"
              f" ignored binary input, raw PTY output, 52x14 resize APC, {read['total']}-byte scrollback blob.")


if __name__=="__main__":
    main()
