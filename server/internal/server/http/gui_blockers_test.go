package http

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	nethttp "net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/rvabraham/spot/server/internal/session"
)

func TestClientUndoClose(t *testing.T) {
	store, h, err := NewSessionControl(func(*nethttp.Request) bool { return true }, session.WithCreator("fixture", func(context.Context, session.BlockRecord) (session.BlockImplementation, error) {
		return testBlock{}, nil
	}))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	srv := httptest.NewServer(h)
	defer srv.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	a, err := OpenControl(ctx, srv.URL+"/api/control", nil)
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	b, err := OpenControl(ctx, srv.URL+"/api/control", nil)
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	call := func(method, args string) json.RawMessage {
		t.Helper()
		raw, err := a.Call(ctx, method, json.RawMessage(args))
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
	sid, wid, bid := created.SessionID, created.Initial[0].WindowID, created.Initial[0].BlockIDs[0]
	payload := fmt.Sprintf(`{"session_id":%q}`, sid)
	call("session.attach", payload)
	sess := store.sessions[0]
	original, _ := sess.Block(bid)
	for _, tc := range []struct{ method, args string }{
		{"block.close", fmt.Sprintf(`{"session_id":%q,"block_id":%q,"undoable":true}`, sid, bid)},
		{"session.close_window", fmt.Sprintf(`{"session_id":%q,"window_id":%q,"undoable":true}`, sid, wid)},
		{"session.destroy", fmt.Sprintf(`{"session_id":%q,"undoable":true}`, sid)},
	} {
		call(tc.method, tc.args)
		if tc.method != "session.destroy" && len(sess.Record().Windows) != 0 {
			t.Fatal(tc.method, "left window visible")
		}
		if _, err := b.Call(ctx, "client.undo_close", json.RawMessage(`{}`)); err == nil {
			t.Fatal("another connection redeemed the close")
		}
		var restored closePlace
		if err := json.Unmarshal(call("client.undo_close", `{}`), &restored); err != nil {
			t.Fatal(err)
		}
		if restored.Session != sid || restored.Window != wid || restored.Block != bid {
			t.Fatalf("%s restored %+v", tc.method, restored)
		}
		if got, _ := sess.Block(bid); got != original {
			t.Fatal(tc.method, "recreated the live block")
		}
		call("session.attach", payload)
	}
	if _, err := a.Call(ctx, "client.undo_close", json.RawMessage(`{}`)); err == nil {
		t.Fatal("undo replay succeeded")
	}
	call("block.close", fmt.Sprintf(`{"session_id":%q,"block_id":%q,"undoable":true,"undo_hold_seconds":0}`, sid, bid))
	if _, err := a.Call(ctx, "client.undo_close", json.RawMessage(`{}`)); err == nil {
		t.Fatal("undo succeeded with hold disabled")
	}
}

func TestSessionAdmissionLimit(t *testing.T) {
	store, _, err := NewSessionControl(func(*nethttp.Request) bool { return true })
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	store.SetMaxSessions(1)
	ctx := context.Background()
	if _, err := store.create(ctx, createSessionArgs{}); err != nil {
		t.Fatal(err)
	}
	if _, err := store.create(ctx, createSessionArgs{}); err == nil || !strings.Contains(err.Error(), "maximum of 1 sessions") {
		t.Fatalf("second session: %v", err)
	}
}

func TestTunnelDialRequiresCurrentOwner(t *testing.T) {
	origin, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer origin.Close()
	go func() {
		conn, err := origin.Accept()
		if err != nil {
			return
		}
		defer conn.Close()
		request, err := io.ReadAll(conn)
		if err == nil {
			_, _ = conn.Write(request)
		}
	}()
	store, h, err := NewSessionControl(func(*nethttp.Request) bool { return true }, TunnelCreator())
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	srv := httptest.NewServer(h)
	defer srv.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
	defer cancel()
	a, err := OpenControl(ctx, srv.URL+"/api/control", nil)
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	b, err := OpenControl(ctx, srv.URL+"/api/control", nil)
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	call := func(c *ControlClient, method, args string) json.RawMessage {
		t.Helper()
		out, err := c.Call(ctx, method, json.RawMessage(args))
		if err != nil {
			t.Fatal(method, err)
		}
		return out
	}
	var sess sessionTarget
	if err := json.Unmarshal(call(a, "session.create", `{}`), &sess); err != nil {
		t.Fatal(err)
	}
	args := fmt.Sprintf(`{"session_id":%q}`, sess.SessionID)
	call(a, "session.attach", args)
	call(b, "session.attach", args)
	var block blockTarget
	if err := json.Unmarshal(call(a, "session.new_block", fmt.Sprintf(`{"session_id":%q,"flavor":"com.superlogical.tunnel.dial","options":{"host":"127.0.0.1","port":%d}}`, sess.SessionID, origin.Addr().(*net.TCPAddr).Port)), &block); err != nil {
		t.Fatal(err)
	}
	args = fmt.Sprintf(`{"session_id":%q,"block_id":%q,"data_ref_id":"conn:fixture","subprotocol":"rex.data.bytes.v1"}`, sess.SessionID, block.BlockID)
	if _, err := b.Call(ctx, "data.connect", json.RawMessage(args)); err == nil {
		t.Fatal("non-owner received a ticket")
	}
	var ticket fileTicketResult
	if err := json.Unmarshal(call(a, "data.connect", args), &ticket); err != nil {
		t.Fatal(err)
	}
	stream, err := OpenBytes(ctx, srv.URL+"/api/data", ticket.Ticket, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer stream.Close()
	if _, err := io.WriteString(stream, "round trip"); err != nil {
		t.Fatal(err)
	}
	if err := stream.CloseWrite(); err != nil {
		t.Fatal(err)
	}
	got, err := io.ReadAll(stream)
	if err != nil || string(got) != "round trip" {
		t.Fatal(string(got), err)
	}
}

func TestTerminalUploadBatch(t *testing.T) {
	store, h, err := NewSessionControl(func(*nethttp.Request) bool { return true }, TerminalCreator())
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	srv := httptest.NewServer(h)
	defer srv.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	c, err := OpenControl(ctx, srv.URL+"/api/control", nil)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	call := func(method, args string) json.RawMessage {
		t.Helper()
		raw, err := c.Call(ctx, method, json.RawMessage(args))
		if err != nil {
			t.Fatal(method, err)
		}
		return raw
	}
	var created struct {
		sessionTarget
		Initial []newWindowResult `json:"initial_windows"`
	}
	if err := json.Unmarshal(call("session.create", `{"initial_windows":[{"layout":{"block":{"flavor":"com.superlogical.terminal.shell","options":{"command":["/bin/cat"],"shell":"none"}}}}]}`), &created); err != nil {
		t.Fatal(err)
	}
	sid, bid := created.SessionID, created.Initial[0].BlockIDs[0]
	call("session.attach", fmt.Sprintf(`{"session_id":%q}`, sid))
	sess := store.sessions[0]
	upload := func(idx, size int, name, contents string) error {
		filename, _ := json.Marshal(name)
		args := fmt.Sprintf(`{"session_id":%q,"block_id":%q,"args":{"ref":"upload:00000000-0000-0000-0000-%012d","name":%s,"size":%d,"batch":"batch","index":%d,"count":2}}`, sid, bid, idx+1, filename, size, idx)
		var ticket fileTicketResult
		if err := json.Unmarshal(call("com.superlogical.terminal.upload_begin", args), &ticket); err != nil {
			t.Fatal(err)
		}
		stream, err := OpenBytes(ctx, srv.URL+"/api/data", ticket.Ticket, nil)
		if err != nil {
			t.Fatal(err)
		}
		defer stream.Close()
		if _, err := io.WriteString(stream, contents); err != nil {
			return err
		}
		if err := stream.CloseWrite(); err != nil {
			return err
		}
		_, err = io.ReadAll(stream)
		return err
	}
	if err := upload(0, 4, "discard", "bad"); err == nil {
		t.Fatal("short upload succeeded")
	}
	if err := upload(1, 3, "../sec\x01ond", "two"); err != nil {
		t.Fatal(err)
	}
	if err := upload(0, 3, "first file", "one"); err != nil {
		t.Fatal(err)
	}
	var dir string
	if err := sess.WithBlockImplementation(bid, func(impl session.BlockImplementation) error {
		u := &impl.(*terminalBlock).uploads
		u.mu.Lock()
		defer u.mu.Unlock()
		dir = u.dir
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	for name, want := range map[string]string{"first file": "one", "second": "two"} {
		files, err := filepath.Glob(filepath.Join(dir, "file-*", name))
		if err != nil || len(files) != 1 {
			t.Fatal(name, files, err)
		}
		got, err := os.ReadFile(files[0])
		if err != nil || string(got) != want {
			t.Fatal(name, string(got), err)
		}
	}
	tick := time.NewTicker(10 * time.Millisecond)
	defer tick.Stop()
	for {
		got, err := sess.CallBlockAPI(ctx, bid, "com.superlogical.terminal", "format", json.RawMessage(`{"format":"text","unwrap":true}`))
		if err != nil {
			t.Fatal(err)
		}
		out := got.(map[string]any)["content"].(string)
		i, j := strings.Index(out, "first file'"), strings.Index(out, "second'")
		if i >= 0 && j > i {
			break
		}
		select {
		case <-tick.C:
		case <-ctx.Done():
			t.Fatalf("upload paths not typed in batch order: %q", out)
		}
	}
}
