package server

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"
)

func TestSessionCreateRetryScopedToClient(t *testing.T) {
	ctx := context.Background()
	s := NewConfig(Config{})
	defer s.Close()
	identity := ClientIdentity{Kind: "anonymous", Transport: "tcp", Display: "anonymous"}
	req := Request{Method: "session.create", Payload: json.RawMessage(`{"idempotency_key":"retry"}`)}
	call := func(id string) CreateSessionOutput {
		t.Helper()
		stream, err := s.NewStream(ctx, StreamPrincipal{ClientID: id, Identity: identity})
		if err != nil {
			t.Fatal(err)
		}
		defer stream.Close()
		value, err := stream.APIHandler().ServeAPI(ctx, req)
		if err != nil {
			t.Fatal(err)
		}
		return value.(CreateSessionOutput)
	}
	first := call("client:a")
	if retry := call("client:a"); retry.SessionID != first.SessionID {
		t.Fatalf("retry created %v, expected %v", retry.SessionID, first.SessionID)
	}
	if another := call("client:b"); another.SessionID == first.SessionID {
		t.Fatal("another client replayed the first client's creation")
	}
	if count := s.Sessions().Count(); count != 2 {
		t.Fatalf("session count = %d", count)
	}
}

func TestIdempotencyReplaysOnlySuccess(t *testing.T) {
	key, err := requestIdempotencyKey([]byte(`{"idempotency_key":"request"}`))
	if err != nil || key != "request" {
		t.Fatalf("key: %q, %v", key, err)
	}
	cache := &idempotencyCache{lifetime: time.Minute, max: 2}
	ctx := context.Background()
	id := idempotencyID{"principal", "session.create", key}
	failure := errors.New("failed")
	if _, replay, err := cache.do(ctx, id, func() (any, error) { return nil, failure }); replay || err != failure {
		t.Fatalf("first error: replay=%t error=%v", replay, err)
	}
	if _, replay, err := cache.do(ctx, id, func() (any, error) { return "result", nil }); replay || err != nil {
		t.Fatalf("retry: replay=%t error=%v", replay, err)
	}
	value, replay, err := cache.do(ctx, id, func() (any, error) { t.Fatal("executed a cached operation"); return nil, nil })
	if value != "result" || !replay || err != nil || cache.len() != 1 {
		t.Fatalf("cached result: value=%v replay=%t error=%v", value, replay, err)
	}
}
