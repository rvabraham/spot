package server

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/rvabraham/spot/server/sdk/apitypes"
)

func TestOversizedEventRetainsSequence(t *testing.T) {
	s := NewConfig(Config{})
	defer s.Close()
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	stream, err := s.NewStream(ctx, StreamPrincipal{ClientID: "client:drop"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := stream.attachAll(SessionAttachAllInput{EventScope: "all"}); err != nil {
		t.Fatal(err)
	}
	sid, bid := apitypes.NewSessionID(), apitypes.NewBlockID()
	event := map[string]any{"type": "session_event", "payload": map[string]any{
		"session_id": sid, "event": map[string]any{"type": "block_event", "payload": map[string]any{
			"block_id": bid, "creator_name": "test.data", "name": "result", "payload": strings.Repeat("x", maxControlEventSize),
		}},
	}}
	raw, err := json.Marshal(event)
	if err != nil {
		t.Fatal(err)
	}
	s.emitEvent(event)
	s.emitEvent(map[string]any{"type": "next", "payload": struct{}{}})
	first, err := stream.nextEvent(ctx)
	if err != nil || first.Kind != "event_dropped" || first.Seq != 1 {
		t.Fatalf("replacement = %v/%d, error = %v", first.Kind, first.Seq, err)
	}
	var replacement struct{ Payload droppedEvent }
	if err := json.Unmarshal(first.Payload, &replacement); err != nil {
		t.Fatal(err)
	}
	if want := (droppedEvent{EventType: "block_event", SessionID: sid, BlockID: bid, CreatorName: "test.data", BlockEventName: "result", Size: len(raw)}); replacement.Payload != want {
		t.Fatalf("replacement payload = %+v, want %+v", replacement.Payload, want)
	}
	next, err := stream.nextEvent(ctx)
	if err != nil || next.Kind != "next" || next.Seq != 2 {
		t.Fatalf("next event = %v/%d, error = %v", next.Kind, next.Seq, err)
	}
}

func TestServerStatusAndVersion(t *testing.T) {
	s := NewConfig(Config{Revision: 31, MinRevision: 30})
	t.Cleanup(func() { _ = s.Close() })
	if revision, err := s.negotiateRevision(35, 29); err != nil || revision != 31 {
		t.Fatalf("negotiate revision = %d, %v", revision, err)
	}
	var mismatch *ControlRevisionError
	if _, err := s.negotiateRevision(29, 28); !errors.As(err, &mismatch) {
		t.Fatalf("incompatible revisions = %v", err)
	}
	s.SetRuntimeInfo(RuntimeInfo{ExitEmpty: true})
	if _, err := s.sessions.create(); err != nil {
		t.Fatal(err)
	}
	result, err := s.ServeAPI(context.Background(), Request{Method: "server.status"})
	status, _ := result.(ServerStatusOutput)
	if err != nil || status.SessionCount != 1 || !status.ExitEmpty || status.InstanceID == "" {
		t.Fatalf("status: %+v, %v", status, err)
	}
	result, err = s.ServeAPI(context.Background(), Request{Method: "server.version"})
	version, _ := result.(VersionOutput)
	if err != nil || version.APIRevision != status.APIRevision || version.Platform == "" || version.RexVersion == "" {
		t.Fatalf("version: %+v, %v", version, err)
	}
	if _, err := s.ServeAPI(context.Background(), Request{Method: "server.status", Payload: []byte(`{"unexpected":true}`)}); err == nil {
		t.Fatal("accepted an unknown status argument")
	}
	if _, err := s.ServeAPI(context.Background(), Request{Method: "server.stop"}); err == nil || !strings.HasPrefix(err.Error(), "forbidden:") {
		t.Fatalf("non-local stop: %v", err)
	}
}

func TestServerReadinessAndListeners(t *testing.T) {
	var s Server
	ready := s.Ready()
	select {
	case <-ready:
		t.Fatal("server is ready before MarkReady")
	default:
	}
	s.MarkReady()
	s.MarkReady()
	select {
	case <-ready:
	default:
		t.Fatal("readiness was not signaled")
	}

	s.SetRuntimeInfo(RuntimeInfo{})
	info := s.RuntimeInfo()
	if info.PID != os.Getpid() || info.InstanceID == "" || info.StartedAt.IsZero() {
		t.Fatalf("runtime defaults were not set: %#v", info)
	}

	events := make(chan event, 1)
	s.EventListener(events)
	var last event
	unlisten := s.Listen(func(ev event) { last = ev })
	s.emitEvent("started")
	if ev := <-events; ev != "started" || last != ev {
		t.Fatalf("wrong event delivery: %v, %v", ev, last)
	}
	unlisten()
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	if _, ok := <-events; ok {
		t.Fatal("listener not closed")
	}
}

func TestEventReplayAndLiveFilter(t *testing.T) {
	bus := NewEventBus(2)
	if _, err := bus.Publish("session_created", "first"); err != nil {
		t.Fatal(err)
	}
	events, cancel, err := bus.Subscribe("session_created", 0)
	if err != nil {
		t.Fatal(err)
	}
	defer cancel()
	_, _ = bus.Publish("client_joined", "ignored")
	_, _ = bus.Publish("session_created", "second")
	for _, seq := range []uint64{1, 3} {
		select {
		case ev := <-events:
			if ev.Seq != seq {
				t.Fatal(ev)
			}
		default:
			t.Fatal("event not delivered")
		}
	}
	if _, _, err := bus.Subscribe("", 0); !errors.Is(err, ErrReplayGap) {
		t.Fatal(err)
	}
	cancel()
	if _, ok := <-events; ok {
		t.Fatal("subscription not closed")
	}
}
