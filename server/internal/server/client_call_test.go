package server

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"
)

func TestClientPerformDirectedReply(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	s := NewConfig(Config{})
	defer s.Close()
	stream := func(id string) *Stream {
		t.Helper()
		out, err := s.NewStream(ctx, StreamPrincipal{ClientID: id})
		if err != nil {
			t.Fatal(err)
		}
		return out
	}
	requester, target := stream("client:requester"), stream("client:target")
	replies := make(chan callReply, 1)
	go func() {
		v, err := requester.APIHandler().ServeAPI(ctx, Request{Method: "client.perform", Payload: json.RawMessage(`{"client_id":"client:target","action":"pane.split"}`)})
		if err != nil {
			replies <- callReply{err: err}
			return
		}
		result := v.(clientPerformOutput)
		if result.PerformedBy != "client:target" {
			replies <- callReply{err: errors.New("wrong performer")}
			return
		}
		replies <- callReply{result: result.Result}
	}()
	ev, err := target.nextEvent(ctx)
	if err != nil || ev.Kind != "client_perform_requested" {
		t.Fatalf("target event = %+v, %v", ev, err)
	}
	var event struct{ Payload clientPerformRequest }
	if err := json.Unmarshal(ev.Payload, &event); err != nil {
		t.Fatal(err)
	}
	if event.Payload.Requester.ClientID != "client:requester" || event.Payload.Origin != "api" {
		t.Fatalf("request = %+v", event.Payload)
	}
	body, err := json.Marshal(clientReplyInput{CallID: event.Payload.CallID, Result: json.RawMessage("42")})
	if err != nil {
		t.Fatal(err)
	}
	req := Request{Method: "client.reply", Payload: body}
	if _, err := requester.APIHandler().ServeAPI(ctx, req); err == nil {
		t.Fatal("accepted a reply from the wrong stream")
	}
	if _, err := target.APIHandler().ServeAPI(ctx, req); err != nil {
		t.Fatal(err)
	}
	select {
	case answer := <-replies:
		if answer.err != nil || string(answer.result) != "42" {
			t.Fatalf("perform result = %s, %v", answer.result, answer.err)
		}
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
}

func TestPendingCallsValidateAndConsumeReply(t *testing.T) {
	var calls pendingCalls
	invalid := errors.New("invalid result")
	id, reply := calls.addChecked(context.Background(), true, func(value json.RawMessage) error {
		if string(value) != "42" {
			return invalid
		}
		return nil
	}, nil)
	if _, ok, err := calls.take(id, json.RawMessage("0"), nil); ok || err != invalid {
		t.Fatalf("invalid take: ok=%v err=%v", ok, err)
	}
	call, ok, err := calls.take(id, json.RawMessage("42"), nil)
	if !ok || err != nil || !call.perform {
		t.Fatalf("valid take: ok=%v err=%v", ok, err)
	}
	call.reply <- callReply{result: json.RawMessage("42")}
	if got, ok := calls.abandon(id, reply); !ok || string(got.result) != "42" {
		t.Fatalf("reply: %+v, %t", got, ok)
	}
	if _, ok, err := calls.take(id, nil, nil); ok || err != nil {
		t.Fatalf("consumed take: ok=%v err=%v", ok, err)
	}
	id, reply = calls.add(false)
	if _, ok := calls.abandon(id, reply); ok {
		t.Fatal("outstanding call unexpectedly had a reply")
	}
}
