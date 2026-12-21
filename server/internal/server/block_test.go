package server

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/rvabraham/spot/server/internal/session"
	"github.com/rvabraham/spot/server/sdk/apitypes"
)

type apiFixtureBlock struct{ fixtureBlock }

func (apiFixtureBlock) CallAPI(_ context.Context, method string, _ json.RawMessage) (any, error) {
	return method, nil
}

func (apiFixtureBlock) BlockInput(context.Context, string, json.RawMessage) error { return nil }

func TestBlockDispatch(t *testing.T) {
	s := NewConfig(Config{})
	t.Cleanup(func() { _ = s.Close() })
	newBlock := func(context.Context, session.BlockRecord) (session.BlockImplementation, error) {
		return apiFixtureBlock{}, nil
	}
	sess, err := s.sessions.create(session.WithCreator("test.app", newBlock), session.WithCreator("other.app", newBlock))
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	block, err := sess.NewBlock(ctx, "test.app.Sample")
	if err != nil {
		t.Fatal(err)
	}
	args := map[string]any{"session_id": sess.ID(), "block_id": block.ID()}
	call := func(method string) (any, error) {
		t.Helper()
		payload, err := json.Marshal(args)
		if err != nil {
			t.Fatal(err)
		}
		return s.ServeAPI(ctx, Request{Method: method, Payload: payload})
	}
	if result, err := call("test.app.inspect"); err != nil || result != "inspect" {
		t.Fatalf("alias result = %v, %v", result, err)
	}
	args["method"] = "inspect"
	payload, err := json.Marshal(args)
	if err != nil {
		t.Fatal(err)
	}
	if name := s.RequestName("block.method", payload); name != "test.app.inspect" {
		t.Fatalf("request name = %q", name)
	}
	delete(args, "method")
	var mismatch *BlockCreatorMismatchError
	if _, err := call("other.app.inspect"); !errors.As(err, &mismatch) {
		t.Fatalf("creator mismatch = %v", err)
	}
	args["event"] = map[string]string{"type": "paste"}
	if _, err := call("block.event"); err != nil {
		t.Fatal(err)
	}
	delete(args, "event")
	if result, err := call("block.close"); err != nil || result != (BlockCloseOutput{BlockID: block.ID(), Revision: sess.View().ViewRevision}) {
		t.Fatalf("close result = %v, %v", result, err)
	}
}

func TestStreamAttachmentDispatch(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	s := NewConfig(Config{})
	t.Cleanup(func() { _ = s.Close() })
	sess, err := s.sessions.create(session.WithCreator("test.app", func(context.Context, session.BlockRecord) (session.BlockImplementation, error) {
		return apiFixtureBlock{}, nil
	}))
	if err != nil {
		t.Fatal(err)
	}
	block, err := sess.NewBlock(ctx, "test.app.Sample")
	if err != nil {
		t.Fatal(err)
	}
	const clientID = "client:11111111-2222-3333-4444-555555555555"
	identity := ClientIdentity{Kind: "anonymous", Transport: "tcp", Display: "anonymous"}
	stream, err := s.NewStream(ctx, StreamPrincipal{ClientID: clientID, Info: StreamClientInfo{Kind: "app"}, Identity: identity})
	if err != nil {
		t.Fatal(err)
	}
	run := stream.APIHandler().ServeAPI
	sessionArgs, err := json.Marshal(SessionAttachInput{SessionID: sess.ID()})
	if err != nil {
		t.Fatal(err)
	}
	blockArgs, err := json.Marshal(map[string]any{"session_id": sess.ID(), "block_id": block.ID()})
	if err != nil {
		t.Fatal(err)
	}
	var notAttached *StreamSessionNotAttachedError
	if _, err := run(ctx, Request{Method: "test.app.inspect", Payload: blockArgs}); !errors.As(err, &notAttached) {
		t.Fatalf("inspect without attachment: %v", err)
	}
	if out, err := run(ctx, Request{Method: "session.attach", Payload: sessionArgs}); err != nil || out.(SessionAttachOutput).ClientID != clientID {
		t.Fatalf("attach: %+v, %v", out, err)
	}
	if out, err := run(ctx, Request{Method: "test.app.inspect", Payload: blockArgs}); err != nil || out != "inspect" {
		t.Fatalf("inspect: %+v, %v", out, err)
	}
	s.emitEvent(sessionEvent{sessionID: sess.ID(), payload: apitypes.SessionViewChanged{Revision: 7}})
	stop := errors.New("received one event")
	if err := stream.Events(ctx, func(event Event) error {
		if event.Seq != 1 || event.Kind != "session_event" {
			t.Fatalf("stream event = %+v", event)
		}
		return stop
	}); !errors.Is(err, stop) || stream.LastEventSequence() != 1 {
		t.Fatalf("events returned %v, last sequence %d", err, stream.LastEventSequence())
	}
	if _, err := run(ctx, Request{Method: "client.set_label", Payload: json.RawMessage(`{"label":" studio "}`)}); err != nil {
		t.Fatal(err)
	}
	out, err := run(ctx, Request{Method: "client.inspect", Payload: json.RawMessage(`{"client_id":"` + clientID + `"}`)})
	if err != nil || len(out.(ClientInspectOutput).Client.SessionIDs) != 1 || out.(ClientInspectOutput).Client.Info.Label != "studio" {
		t.Fatalf("client.inspect: %+v, %v", out, err)
	}
	out, err = run(ctx, Request{Method: "server.whoami"})
	if err != nil || out.(ServerWhoamiOutput).Principal != identity {
		t.Fatalf("server.whoami: %+v, %v", out, err)
	}
	out, err = run(ctx, Request{Method: "client.list", Payload: json.RawMessage(`{"kinds":["app"]}`)})
	if err != nil || len(out.(ClientListOutput).Clients) != 1 {
		t.Fatalf("client.list: %+v, %v", out, err)
	}
	if _, err := run(ctx, Request{Method: "session.detach", Payload: sessionArgs}); err != nil || sess.HasClient(clientID) {
		t.Fatalf("detach: %v", err)
	}
}
