package http

import (
	"archive/tar"
	"bytes"
	"context"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/rvabraham/spot/server/internal/session"
)

func TestReadDownloadResumesAfterDisconnect(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	done := make(chan error, 2)
	var prior [32]byte
	prior[0], prior[1], prior[24] = 0x81, 0x01, 0x03
	binary.LittleEndian.PutUint32(prior[20:24], 1000)
	handler := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := websocket.Accept(w, r, &websocket.AcceptOptions{Subprotocols: []string{BytesProtocol}})
		if err != nil {
			done <- err
			return
		}
		defer conn.CloseNow()
		hello, err := readDataHandshake(ctx, conn)
		if err != nil {
			done <- err
			return
		}
		frame, chunk := prior, "first"
		if hello.resume {
			if hello.offset != 5 || hello.token != [16]byte(prior[1:17]) {
				done <- errors.New("unexpected RESUME offset or token")
				return
			}
			frame[1], chunk = 0x02, " second"
		}
		if err = conn.Write(ctx, websocket.MessageBinary, frame[:]); err == nil {
			err = conn.Write(ctx, websocket.MessageBinary, []byte(chunk))
		}
		if err == nil && hello.resume {
			err = conn.Write(ctx, websocket.MessageBinary, nil)
		}
		done <- err
	}))
	defer handler.Close()
	client, err := OpenBytes(ctx, handler.URL, base64.RawURLEncoding.EncodeToString(make([]byte, 16)), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	var got bytes.Buffer
	var p [2]byte
	for {
		n, err := client.ReadDownload(p[:])
		got.Write(p[:n])
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
	}
	if got.String() != "first second" {
		t.Fatal(got.String())
	}
	for range 2 {
		if err := <-done; err != nil {
			t.Fatal(err)
		}
	}
}

type testDataBlock struct{ testBlock }

func (testDataBlock) ServeBlockData(_ context.Context, ref string, stream io.ReadWriter) error {
	if ref != "fixture" {
		return session.ErrBlockNotFound
	}
	_, err := io.Copy(stream, stream)
	return err
}

func TestConnectBlockData(t *testing.T) {
	store, h, err := NewSessionControl(func(*http.Request) bool { return true }, session.WithCreator("com.superlogical.fs", func(context.Context, session.BlockRecord) (session.BlockImplementation, error) {
		return testDataBlock{}, nil
	}))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	srv := httptest.NewServer(h)
	defer srv.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	client, err := OpenControl(ctx, srv.URL+"/api/control", nil)
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	call := func(method string, args any, out any) error {
		payload, err := json.Marshal(args)
		if err != nil {
			return err
		}
		raw, err := client.Call(ctx, method, payload)
		if err != nil || out == nil {
			return err
		}
		return json.Unmarshal(raw, out)
	}
	var sess sessionTarget
	if err := call("session.create", struct{}{}, &sess); err != nil {
		t.Fatal(err)
	}
	var block blockTarget
	if err := call("session.new_block", map[string]any{"session_id": sess.SessionID, "flavor": "com.superlogical.fs.fs"}, &block); err != nil {
		t.Fatal(err)
	}
	request := map[string]any{"session_id": sess.SessionID, "block_id": block.BlockID, "data_ref_id": "fixture", "subprotocol": BytesProtocol}
	if err := call("data.connect", request, nil); err == nil {
		t.Fatal("accepted without attachment")
	}
	if err := call("session.attach", sess, nil); err != nil {
		t.Fatal(err)
	}
	var reply fileTicketResult
	if err := call("data.connect", request, &reply); err != nil {
		t.Fatal(err)
	}
	stream, err := OpenBytes(ctx, srv.URL+"/api/data", reply.Ticket, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer stream.Close()
	if _, err := io.WriteString(stream, "message"); err != nil {
		t.Fatal(err)
	}
	if err := stream.CloseWrite(); err != nil {
		t.Fatal(err)
	}
	out, err := io.ReadAll(stream)
	if err != nil || string(out) != "message" {
		t.Fatal(string(out), err)
	}
	if other, err := OpenBytes(ctx, srv.URL+"/api/data", reply.Ticket, nil); err == nil {
		other.Close()
		t.Fatal("reused ticket")
	} else {
		var rejected *dataRejectError
		if !errors.As(err, &rejected) || rejected.reason != 1 {
			t.Fatalf("expected a typed ticket rejection, got %v", err)
		}
	}
}

func TestBootstrapBlockData(t *testing.T) {
	store, h, err := NewSessionControl(func(*http.Request) bool { return true }, session.WithCreator("fixture", func(context.Context, session.BlockRecord) (session.BlockImplementation, error) {
		return testDataBlock{}, nil
	}))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	srv := httptest.NewServer(h)
	defer srv.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	client, err := OpenControl(ctx, srv.URL+"/api/control", nil)
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	call := func(method, args string) json.RawMessage {
		t.Helper()
		raw, err := client.Call(ctx, method, json.RawMessage(args))
		if err != nil {
			t.Fatal(method, err)
		}
		return raw
	}
	var created struct {
		sessionTarget
		Initial []newWindowResult `json:"initial_windows"`
	}
	if err := json.Unmarshal(call("session.create", `{"initial_windows":[{"layout":{"block":{"flavor":"fixture.Shell"}}}]}`), &created); err != nil {
		t.Fatal(err)
	}
	call("session.new_block", `{"session_id":"`+created.SessionID.String()+`","flavor":"fixture.Shell"}`)
	if _, err := client.Call(ctx, "session.bootstrap", json.RawMessage(`{"event_scope":"session","data_tickets":[{"creator_name":"fixture"}]}`)); err == nil || !strings.Contains(err.Error(), "bad_request") {
		t.Fatal(err)
	}
	var result struct {
		Tickets []bootstrapDataTicket `json:"data_tickets"`
	}
	if err := json.Unmarshal(call("session.bootstrap", `{"event_scope":"session","data_tickets":[{"creator_name":"fixture","data_ref_id":"fixture","subprotocol":"rex.data.bytes.v1"}]}`), &result); err != nil {
		t.Fatal(err)
	}
	if len(result.Tickets) != 1 {
		t.Fatalf("tickets = %+v", result.Tickets)
	}
	ticket := result.Tickets[0]
	if ticket.SessionID != created.SessionID || ticket.BlockID != created.Initial[0].BlockIDs[0] || ticket.Ref != "fixture" || ticket.Subprotocol != BytesProtocol || ticket.Expires <= 0 {
		t.Fatalf("ticket = %+v", ticket.blockTarget)
	}
	stream, err := OpenBytes(ctx, srv.URL+"/api/data", ticket.Ticket, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer stream.Close()
	if _, err := io.WriteString(stream, "echo"); err != nil {
		t.Fatal(err)
	}
	if err := stream.CloseWrite(); err != nil {
		t.Fatal(err)
	}
	got, err := io.ReadAll(stream)
	if err != nil || string(got) != "echo" {
		t.Fatal(string(got), err)
	}
}

func TestFixtureFileData(t *testing.T) {
	dir := t.TempDir()
	store, h, err := NewSessionControl(func(*http.Request) bool { return true }, FilesystemCreator(dir))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	srv := httptest.NewServer(h)
	defer srv.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	c, err := OpenControl(ctx, srv.URL+"/api/control", nil)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	call := func(method string, args any, out any) {
		t.Helper()
		payload, err := json.Marshal(args)
		if err != nil {
			t.Fatal(err)
		}
		raw, err := c.Call(ctx, method, payload)
		if err != nil {
			t.Fatal(err)
		}
		if err = json.Unmarshal(raw, out); err != nil {
			t.Fatal(err)
		}
	}
	var sess sessionTarget
	call("session.create", struct{}{}, &sess)
	var block blockTarget
	call("session.new_block", map[string]any{"session_id": sess.SessionID, "flavor": "com.superlogical.fs.fs"}, &block)
	block.sessionTarget = sess
	start := func(method string, args any) fileTicketResult {
		t.Helper()
		var reply fileTicketResult
		call(method, struct {
			blockTarget
			Args any `json:"args"`
		}{block, args}, &reply)
		return reply
	}
	upload := start("com.superlogical.fs.upload_begin", map[string]any{"ref": "upload:00000000-0000-0000-0000-000000000001", "path": "result", "roots": 1, "entries": 1, "size": 3})
	stream, err := OpenBytes(ctx, srv.URL+"/api/data", upload.Ticket, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer stream.Close()
	var wire bytes.Buffer
	tw := tar.NewWriter(&wire)
	if err := tw.WriteHeader(&tar.Header{Name: "source", Mode: 0600, Size: 3}); err != nil {
		t.Fatal(err)
	}
	if _, err := tw.Write([]byte("rex")); err != nil {
		t.Fatal(err)
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := stream.Write(wire.Bytes()); err != nil {
		t.Fatal(err)
	}
	if err := stream.CloseWrite(); err != nil {
		t.Fatal(err)
	}
	if data, err := io.ReadAll(stream); err != nil || len(data) != 0 {
		t.Fatal(data, err)
	}
	if data, err := os.ReadFile(filepath.Join(dir, "result")); err != nil || string(data) != "rex" {
		t.Fatal(string(data), err)
	}
	if reused, err := OpenBytes(ctx, srv.URL+"/api/data", upload.Ticket, nil); err == nil {
		reused.Close()
		t.Fatal("ticket reused")
	}
	download := start("com.superlogical.fs.download_begin", map[string]any{"ref": "download:00000000-0000-0000-0000-000000000001", "paths": []string{"res*"}})
	input, err := OpenBytes(ctx, srv.URL+"/api/data", download.Ticket, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer input.Close()
	if err := input.CloseWrite(); err != nil {
		t.Fatal(err)
	}
	tr := tar.NewReader(input)
	hdr, err := tr.Next()
	if err != nil || hdr.Name != "result" {
		t.Fatal(hdr, err)
	}
	if data, err := io.ReadAll(tr); err != nil || string(data) != "rex" {
		t.Fatal(string(data), err)
	}
	if _, err := tr.Next(); err != io.EOF {
		t.Fatal(err)
	}
	if data, err := io.ReadAll(input); err != nil || len(data) != 0 {
		t.Fatal(data, err)
	}

	big := bytes.Repeat([]byte("abcdef"), maxDataFrame)
	if err := os.WriteFile(filepath.Join(dir, "large"), big, 0600); err != nil {
		t.Fatal(err)
	}
	resume := start("com.superlogical.fs.download_begin", map[string]any{"ref": "download:00000000-0000-0000-0000-000000000002", "paths": []string{"large"}})
	connect := func(frame []byte) (*websocket.Conn, []byte) {
		t.Helper()
		conn, _, err := websocket.Dial(ctx, srv.URL+"/api/data", &websocket.DialOptions{Subprotocols: []string{BytesProtocol}})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = conn.CloseNow() })
		conn.SetReadLimit(maxDataFrame)
		if err := conn.Write(ctx, websocket.MessageBinary, frame); err != nil {
			t.Fatal(err)
		}
		kind, data, err := conn.Read(ctx)
		if err != nil || kind != websocket.MessageBinary {
			t.Fatal(kind, err)
		}
		return conn, data
	}
	key, err := base64.RawURLEncoding.DecodeString(resume.Ticket)
	if err != nil {
		t.Fatal(err)
	}
	conn, welcome := connect(append([]byte{1}, key...))
	if len(welcome) != 32 || welcome[0] != 0x81 || binary.LittleEndian.Uint32(welcome[20:24]) == 0 {
		t.Fatal("missing resumable welcome")
	}
	_, prefix, err := conn.Read(ctx)
	if err != nil || len(prefix) < 100 {
		t.Fatal(len(prefix), err)
	}
	_ = conn.CloseNow()
	frame := make([]byte, 25)
	frame[0] = 2
	copy(frame[1:17], welcome[1:17])
	binary.LittleEndian.PutUint64(frame[17:], 100)
	var resumed *websocket.Conn
	var next []byte
	for {
		resumed, next = connect(frame)
		if len(next) == 32 && next[0] == 0x81 {
			break
		}
		_ = resumed.CloseNow()
		if !bytes.Equal(next, []byte{0x82, 6}) {
			t.Fatal("resume rejected:", next)
		}
		time.Sleep(time.Millisecond)
	}
	if bytes.Equal(welcome[1:17], next[1:17]) || !bytes.Equal(welcome[24:], next[24:]) {
		t.Fatal("resume did not rotate token and preserve nonce")
	}
	_, reject := connect(frame)
	if !bytes.Equal(reject, []byte{0x82, 1}) {
		t.Fatal("old token accepted:", reject)
	}
	out := append([]byte(nil), prefix[:100]...)
	for {
		_, frame, err := resumed.Read(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if len(frame) == 0 {
			break
		}
		out = append(out, frame...)
	}
	replayed := tar.NewReader(bytes.NewReader(out))
	if hdr, err := replayed.Next(); err != nil || hdr.Name != "large" {
		t.Fatal(hdr, err)
	}
	if data, err := io.ReadAll(replayed); err != nil || !bytes.Equal(data, big) {
		t.Fatal("resumed tar did not match", err)
	}
	resume = start("com.superlogical.fs.download_begin", map[string]any{"ref": "download:00000000-0000-0000-0000-000000000003", "paths": []string{"large"}})
	client, err := OpenBytes(ctx, srv.URL+"/api/data", resume.Ticket, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	var partial [100]byte
	if _, err := io.ReadFull(client, partial[:]); err != nil {
		t.Fatal(err)
	}
	for {
		err := client.Resume(ctx)
		if err == nil {
			break
		}
		var reject *dataRejectError
		if !errors.As(err, &reject) || reject.reason != 6 {
			t.Fatal(err)
		}
		select {
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		case <-time.After(time.Millisecond):
		}
	}
	archive := tar.NewReader(io.MultiReader(bytes.NewReader(partial[:]), client))
	if header, err := archive.Next(); err != nil || header.Name != "large" {
		t.Fatal(header, err)
	}
	if got, err := io.ReadAll(archive); err != nil || !bytes.Equal(got, big) {
		t.Fatal("client resumed at the wrong byte offset", err)
	}
}
