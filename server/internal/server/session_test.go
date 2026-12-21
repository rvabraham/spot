package server

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	"github.com/rvabraham/spot/server/internal/session"
	"github.com/rvabraham/spot/server/sdk/apitypes"
)

func TestSessionsLifecycle(t *testing.T) {
	sessions := NewSessions(nil, WithLimits(Limits{Sessions: 2}))
	t.Cleanup(sessions.Close)
	a, err := session.New()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(a.Close)
	_, changed := sessions.Activity()
	if err := sessions.Adopt(a); err != nil {
		t.Fatal(err)
	}
	b, err := sessions.create()
	if err != nil {
		t.Fatal(err)
	}
	var limited *SessionAdmissionLimitedError
	if _, err := sessions.create(); !errors.As(err, &limited) {
		t.Fatalf("creating over limit: %v", err)
	}
	select {
	case <-changed:
	default:
		t.Fatal("adoption did not signal activity")
	}
	if count := sessions.Count(); count != 2 {
		t.Fatalf("count = %d", count)
	}
	id := a.ID()
	if err := sessions.Move(b.ID(), &id); err != nil {
		t.Fatal(err)
	}
	if listed := sessions.snapshot(); len(listed) != 2 || listed[0].SessionID != b.ID() {
		t.Fatalf("wrong session order: %#v", listed)
	}
	restore, release, ok := sessions.hold(id)
	if !ok || sessions.Count() != 1 {
		t.Fatal("holding did not remove the session")
	}
	if err := restore(); err != nil {
		t.Fatal(err)
	}
	release()
	if err := sessions.destroy(id, false); err != nil {
		t.Fatal(err)
	}
	if _, ok := sessions.Lookup(id); ok {
		t.Fatal("destroyed session still registered")
	}
	sessions.Close()
	var closed *SessionAdmissionClosedError
	if err := sessions.Adopt(a); !errors.As(err, &closed) {
		t.Fatalf("adopting after close: %v", err)
	}
}

type fixtureBlock struct{}

func (fixtureBlock) Close() error { return nil }

func TestSessionLifecycleRoutes(t *testing.T) {
	creator := session.NewCreator("local", func(context.Context, session.BlockRecord) (session.BlockImplementation, error) {
		return fixtureBlock{}, nil
	}, session.CreatorInfo{Title: "Local"}, map[string]session.CreatorFlavor{"Terminal": {Title: "Terminal"}}, nil)
	s := NewConfig(Config{Creators: []*session.Creator{creator}})
	t.Cleanup(func() { _ = s.Close() })
	call := func(method, payload string) any {
		t.Helper()
		got, err := s.ServeAPI(context.Background(), Request{Method: method, Payload: json.RawMessage(payload)})
		if err != nil {
			t.Fatal(err)
		}
		return got
	}
	creators := call("block_creator.list", "").(BlockCreatorListOutput).Creators
	if len(creators) != 1 || creators[0].Flavors[0].Flavor != "local.Terminal" {
		t.Fatalf("creators = %#v", creators)
	}
	first := call("session.create", `{"label":"work","initial_windows":[{"window_label":"editor","layout":{"block":{"flavor":"local.Terminal"}}}]}`).(CreateSessionOutput)
	if len(first.InitialWindows) != 1 || len(first.InitialWindows[0].BlockIDs) != 1 {
		t.Fatalf("initial windows = %#v", first.InitialWindows)
	}
	second := call("session.create", "").(CreateSessionOutput)
	call("session.move", `{"session_id":"`+second.SessionID.String()+`","before_session_id":"`+first.SessionID.String()+`"}`)
	sessions := call("session.list", "").(ListSessionsOutput).Sessions
	if len(sessions) != 2 || sessions[0].SessionID != second.SessionID || sessions[1].Label != "work" {
		t.Fatalf("sessions = %#v", sessions)
	}
	labeled := call("session.set_label", `{"session_id":"`+first.SessionID.String()+`","label":"new work"}`).(sessionMethodOutput)
	closed := call("session.close_window", `{"session_id":"`+first.SessionID.String()+`"}`).(sessionMethodOutput)
	sess, ok := s.sessions.Lookup(first.SessionID)
	if !ok || sess.Label() != "new work" || len(sess.View().Windows) != 0 || closed.Revision <= labeled.Revision {
		t.Fatalf("session mutations: %v, %v", labeled, closed)
	}
	call("session.destroy", `{"session_id":"`+first.SessionID.String()+`"}`)
	if _, ok := s.Sessions().Lookup(first.SessionID); ok {
		t.Fatal("destroyed session remains registered")
	}
}

func TestTransferWindow(t *testing.T) {
	s := NewConfig(Config{})
	t.Cleanup(func() { _ = s.Close() })
	option := session.WithCreator("local", func(context.Context, session.BlockRecord) (session.BlockImplementation, error) {
		return fixtureBlock{}, nil
	})
	create := func() *session.Session {
		t.Helper()
		sess, err := s.sessions.create(option)
		if err != nil {
			t.Fatal(err)
		}
		return sess
	}
	ctx := context.Background()
	open := func(sess *session.Session) *session.Window {
		t.Helper()
		b, err := sess.NewBlock(ctx, "local.Terminal")
		if err != nil {
			t.Fatal(err)
		}
		w, err := sess.NewWindow(b.ID())
		if err != nil {
			t.Fatal(err)
		}
		return w
	}
	src, dst := create(), create()
	moved, existing := open(src), open(dst)
	before := existing.ID()
	in := TransferWindowInput{SessionID: src.ID(), WindowID: moved.ID(), ToSessionID: dst.ID(), BeforeWindowID: &before}
	payload, err := json.Marshal(in)
	if err != nil {
		t.Fatal(err)
	}
	got, err := s.ServeAPI(ctx, Request{Method: "session.transfer_window", Payload: payload})
	if err != nil {
		t.Fatal(err)
	}
	if want := (TransferWindowOutput{Revision: src.View().ViewRevision, ToRevision: dst.View().ViewRevision}); got != want {
		t.Fatalf("revisions = %v, want %v", got, want)
	}
	if src.Window(moved.ID()) != nil || dst.Window(moved.ID()) == nil || dst.FocusedWindow() != existing {
		t.Fatal("transfer did not preserve destination focus and window ID")
	}
	for w := range dst.Windows() {
		if w.ID() != moved.ID() {
			t.Fatal("transferred window was not inserted before its anchor")
		}
		break
	}
}

func TestFocusHistoryReversesForPrincipal(t *testing.T) {
	sessions := NewSessions(nil)
	t.Cleanup(sessions.Close)
	sess, err := sessions.create(session.WithCreator("local", func(context.Context, session.BlockRecord) (session.BlockImplementation, error) {
		return fixtureBlock{}, nil
	}))
	if err != nil {
		t.Fatal(err)
	}
	var ids []apitypes.BlockID
	for range 2 {
		block, err := sess.NewBlock(context.Background(), "local.Terminal")
		if err != nil {
			t.Fatal(err)
		}
		if _, err := sess.NewWindow(block.ID()); err != nil {
			t.Fatal(err)
		}
		if _, err := sess.FocusBlock(block.ID()); err != nil {
			t.Fatal(err)
		}
		ids = append(ids, block.ID())
		sessions.RecordFocus("alice", sess.ID())
	}
	filter := focusFilter{session: sess.ID()}
	if _, ok := sessions.reverseFocus("bob", 0, filter); ok {
		t.Fatal("another principal could see Alice's history")
	}
	if recent := sessions.recentFocusFor("alice", sess.ID(), 2); len(recent) != 2 || recent[0].block != ids[1] {
		t.Fatalf("unexpected recent focus: %v", recent)
	}
	visit, ok := sessions.reverseFocus("alice", 0, filter)
	if !ok || visit.place.block != ids[0] || sess.FocusedPlace().BlockID != ids[0] {
		t.Fatalf("reverse focus did not restore the previous block: %v, %t", visit, ok)
	}
}
