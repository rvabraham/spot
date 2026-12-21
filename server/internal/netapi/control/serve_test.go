package control

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"
)

type testPinger func(context.Context) error

func (p testPinger) Ping(ctx context.Context) error { return p(ctx) }

func TestConfirmingPingerRequiresSuccessfulPing(t *testing.T) {
	want := errors.New("no pong")
	confirmed := false
	p := confirmingPinger{peer: testPinger(func(context.Context) error { return want }), confirm: func() { confirmed = true }}
	if err := p.Ping(context.Background()); err != want || confirmed {
		t.Fatalf("failed ping: %v, confirmed %v", err, confirmed)
	}
	p.peer = testPinger(func(context.Context) error { return nil })
	if err := p.Ping(context.Background()); err != nil || !confirmed {
		t.Fatalf("successful ping: %v, confirmed %v", err, confirmed)
	}
}

func TestOrderedTurnHandoff(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	finish := make(chan struct{})
	first := make(chan context.Context, 1)
	s := &server{d: newDispatcher(Welcome{Dispatch: func(ctx context.Context, req Request) (Response, error) {
		if req.ID == "1" {
			first <- ctx
			select {
			case <-finish:
			case <-ctx.Done():
			}
		}
		return Response{}, nil
	}})}
	out := make(chan outgoingMessage, 2)
	executor := orderedExecutor{s: s, out: out, shutdown: func(error) {}}
	queue := make(chan Request, 2)
	queue <- Request{ID: "1"}
	queue <- Request{ID: "2"}
	close(queue)
	done := make(chan error, 1)
	go func() { done <- executor.run(ctx, queue) }()
	select {
	case turn := <-first:
		ReleaseOrderedTurn(turn)
		ReleaseOrderedTurn(turn)
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	select {
	case response := <-out:
		if response.id != "2" {
			t.Fatalf("response %q arrived before second turn", response.id)
		}
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	close(finish)
	if err := <-done; err != nil {
		t.Fatal(err)
	}
}

func TestOversizedEventIncludesDiagnostics(t *testing.T) {
	err := newEventTooLargeError([]byte(`{"type":"event","payload":{"type":"session_event","payload":{"session_id":"s","event":{"type":"block_event","payload":{"block_id":"b","creator_name":"terminal","name":"output"}}}}}`))
	for _, field := range []string{`event="session_event"`, `session_id="s"`, `session_event="block_event"`, `block_id="b"`, `creator="terminal"`, `block_event="output"`} {
		if !strings.Contains(err.Error(), field) {
			t.Fatalf("missing %s in %s", field, err)
		}
	}
}
