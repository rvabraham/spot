package server

import (
	"context"
	"encoding/json"
	"fmt"
	"testing"

	"github.com/rvabraham/spot/server/internal/session"
)

func TestClientUndoClosedSession(t *testing.T) {
	ctx := context.Background()
	s := NewConfig(Config{})
	defer s.Close()
	sess, err := s.sessions.create(session.WithCreator("local", func(context.Context, session.BlockRecord) (session.BlockImplementation, error) {
		return fixtureBlock{}, nil
	}))
	if err != nil {
		t.Fatal(err)
	}
	block, err := sess.NewBlock(ctx, "local.Terminal")
	if err != nil {
		t.Fatal(err)
	}
	window, err := sess.NewWindow(block.ID())
	if err != nil {
		t.Fatal(err)
	}
	stream := func(id string) *Stream {
		t.Helper()
		out, err := s.NewStream(ctx, StreamPrincipal{ClientID: id})
		if err != nil {
			t.Fatal(err)
		}
		return out
	}
	owner, other := stream("client:owner"), stream("client:other")
	call := func(stream *Stream, method, body string) (any, error) {
		return stream.APIHandler().ServeAPI(ctx, Request{Method: method, Payload: json.RawMessage(body)})
	}
	if _, err := call(owner, "session.attach", fmt.Sprintf(`{"session_id":%q}`, sess.ID())); err != nil {
		t.Fatal(err)
	}
	if _, err := call(owner, "session.close_window", fmt.Sprintf(`{"session_id":%q,"undoable":true}`, sess.ID())); err != nil {
		t.Fatal(err)
	}
	if len(sess.View().Windows) != 0 {
		t.Fatal("window was not closed")
	}
	if _, err := call(other, "client.undo_close", "{}"); err == nil {
		t.Fatal("wrong client could restore window")
	}
	windowUndo, err := call(owner, "client.undo_close", "{}")
	if err != nil || windowUndo.(undoCloseOutput).WindowID != window.ID() {
		t.Fatalf("undo window = %v, %v", windowUndo, err)
	}
	if _, err := call(owner, "session.destroy", fmt.Sprintf(`{"session_id":%q,"undoable":true}`, sess.ID())); err != nil {
		t.Fatal(err)
	}
	if _, ok := s.sessions.Lookup(sess.ID()); ok {
		t.Fatal("session still visible")
	}
	if _, err := call(other, "client.undo_close", "{}"); err == nil {
		t.Fatal("wrong client could restore session")
	}
	out, err := call(owner, "client.undo_close", "{}")
	if err != nil || out.(undoCloseOutput).SessionID != sess.ID() {
		t.Fatalf("undo = %v, %v", out, err)
	}
	if restored, ok := s.sessions.Lookup(sess.ID()); !ok || restored != sess {
		t.Fatal("original session was not restored")
	}
}
