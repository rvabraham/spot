package http

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/rvabraham/spot/server/blocks/terminal"
)

func TestPreviewTerminalDataWithoutGhostty(t *testing.T) {
	if terminal.SnapshotsAvailable {
		t.Skip("requires the non-Ghostty build")
	}
	store, handler, err := NewSessionControlRevision(func(*http.Request) bool { return true }, PreviewRevision, TerminalCreator())
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	srv := httptest.NewServer(handler)
	defer srv.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	control, err := OpenControl(ctx, srv.URL+"/api/control", nil, PreviewRevision)
	if err != nil {
		t.Fatal(err)
	}
	defer control.Close()
	call := func(method string, args, result any) {
		t.Helper()
		raw, err := json.Marshal(args)
		if err != nil {
			t.Fatal(err)
		}
		out, err := control.Call(ctx, method, raw)
		if err != nil {
			t.Fatal(method, err)
		}
		if result != nil {
			if err := json.Unmarshal(out, result); err != nil {
				t.Fatal(err)
			}
		}
	}
	var sess sessionTarget
	call("session.create", struct{}{}, &sess)
	call("session.attach", sess, nil)
	var target blockTarget
	call("session.new_block", map[string]any{
		"session_id": sess.SessionID, "flavor": terminal.ShellFlavor,
		"options": map[string]any{"shell": "none", "command": []string{"/bin/cat"}},
	}, &target)
	target.SessionID = sess.SessionID
	var ticket fileTicketResult
	call("data.connect", map[string]any{
		"session_id": sess.SessionID, "block_id": target.BlockID,
		"data_ref_id": "terminal", "subprotocol": TerminalProtocol,
	}, &ticket)
	token, err := base64.RawURLEncoding.DecodeString(ticket.Ticket)
	if err != nil || len(token) != 16 || ticket.Expires != blockDataTicketTTL.Milliseconds() {
		t.Fatalf("invalid ticket: token length %d, expiry %d", len(token), ticket.Expires)
	}
	conn, _, err := websocket.Dial(ctx, srv.URL+"/api/data", &websocket.DialOptions{Subprotocols: []string{TerminalProtocol}})
	if err != nil {
		t.Fatal(err)
	}
	defer conn.CloseNow()
	if err := conn.Write(ctx, websocket.MessageBinary, append([]byte{1}, token...)); err != nil {
		t.Fatal(err)
	}
	kind, welcome, err := conn.Read(ctx)
	if err != nil || kind != websocket.MessageBinary || len(welcome) != 32 || welcome[0] != 0x81 {
		t.Fatalf("invalid terminal welcome: type %v, frame length %d, error %v", kind, len(welcome), err)
	}
	call(previewTerminalInput, map[string]any{
		"session_id": sess.SessionID, "block_id": target.BlockID,
		"args": map[string]any{"parts": []map[string]string{{"text": "live-terminal-marker"}, {"key": "enter"}}},
	}, nil)
	var output []byte
	for !bytes.Contains(output, []byte("live-terminal-marker")) {
		kind, chunk, err := conn.Read(ctx)
		if err != nil || kind != websocket.MessageBinary {
			t.Fatalf("terminal output: type %v, error %v", kind, err)
		}
		output = append(output, chunk...)
	}
}

func TestTerminalReplayOffsets(t *testing.T) {
	mux := terminal.NewOutputMux(func() ([]byte, error) { return []byte("snap"), nil }, nil)
	defer mux.Close()
	r := terminal.ResizeAPC{Cols: 80, Rows: 24}
	prefix := r.Encode([]byte("snap"), 17)
	start := uint64(len(prefix))
	lease, err := mux.RegisterLease(17, r, 8, func() {})
	if err != nil {
		t.Fatal(err)
	}
	stream := &terminalData{lease: lease}
	_, _ = mux.Write([]byte("abcde"))
	if p, _, gap, _ := lease.Chunk(0, maxDataFrame); gap || !bytes.Equal(p, prefix) {
		t.Fatalf("snapshot: %q, gap=%v", p, gap)
	}
	_, _ = mux.Write([]byte("fghi"))
	if _, _, gap, _ := lease.Chunk(start, maxDataFrame); !gap {
		t.Fatal("evicted offset accepted")
	}
	var replay []byte
	offset := start + 2
	for {
		p, wait, gap, _ := lease.Chunk(offset, maxDataFrame)
		if gap {
			t.Fatal("retained offset rejected")
		}
		if wait != nil {
			break
		}
		replay = append(replay, p...)
		offset += uint64(len(p))
	}
	if !bytes.Equal(replay, []byte("cdefghi")) {
		t.Fatalf("replay: %q", replay)
	}
	lease.MarkSent(offset)
	if stream.rejectOffset(start) != 3 || stream.rejectOffset(start+2) != 0 {
		t.Fatal("initial resume should accept retained offsets only")
	}
	lease.SealCatchup()
	if stream.rejectOffset(offset-1) != 3 || stream.rejectOffset(offset) != 0 || stream.rejectOffset(offset+1) != 5 {
		t.Fatal("catch-up retry should reject below-floor and future offsets distinctly")
	}
}

func TestTerminalLeaseCompletionAndNonce(t *testing.T) {
	mux := terminal.NewOutputMux(nil, nil)
	defer mux.Close()
	resize := terminal.ResizeAPC{Cols: 80, Rows: 24}
	exit := terminal.ChildExitedAPC{ExitCode: -1}
	cancelled := false
	for _, nonce := range []uint64{17, 1234} {
		lease, err := mux.RegisterLease(nonce, resize, terminalReplayBytes, func() { cancelled = true })
		if err != nil {
			t.Fatal(err)
		}
		if nonce == 17 {
			mux.Complete(exit)
		}
		initial, _, _, _ := lease.Chunk(0, maxDataFrame)
		if !bytes.Equal(initial, resize.Encode(nil, nonce)) {
			t.Fatalf("resize for nonce %d: %q", nonce, initial)
		}
		offset := uint64(len(initial))
		payload, _, gap, _ := lease.Chunk(offset, maxDataFrame)
		if gap || !bytes.Equal(payload, exit.Encode(nil, nonce)) {
			t.Fatalf("exit for nonce %d: %q, gap=%v", nonce, payload, gap)
		}
		if _, _, _, finished := lease.Chunk(offset+uint64(len(payload)), maxDataFrame); !finished {
			t.Fatal("expected completion after final bytes")
		}
	}
	mux.CancelLeases()
	if !cancelled {
		t.Fatal("closing the terminal did not cancel its leases")
	}
}
