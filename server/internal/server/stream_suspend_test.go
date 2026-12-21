package server

import (
	"context"
	"encoding/json"
	"testing"
	"time"
)

func TestControlReconnectRotatesTokenAndPreservesStream(t *testing.T) {
	ctx := context.Background()
	s := NewConfig(Config{Revision: 31, MinRevision: 30, ReconnectGrace: time.Minute})
	defer s.Close()
	observer, err := s.NewStream(ctx, StreamPrincipal{ClientID: "observer"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = observer.attachAll(SessionAttachAllInput{EventScope: "all"}); err != nil {
		t.Fatal(err)
	}
	eventCtx, cancel := context.WithTimeout(ctx, time.Second)
	defer cancel()
	expectEvent := func(kind, state string) {
		t.Helper()
		event, err := observer.nextEvent(eventCtx)
		if err != nil || event.Kind != kind {
			t.Fatalf("event = %+v, %v; want %s", event, err, kind)
		}
		if state != "" {
			var decoded struct{ Payload struct{ Client ClientView } }
			if err = json.Unmarshal(event.Payload, &decoded); err != nil || decoded.Payload.Client.ConnectionState != state {
				t.Fatalf("event = %s, %v; want state %s", event.Payload, err, state)
			}
		}
	}
	principal := StreamPrincipal{ClientID: "client:11111111-2222-3333-4444-555555555555", Local: true}
	hello := ControlHello{APIRevision: 32, APIMinRevision: 30}
	first, err := s.ConnectStream(ctx, principal, hello)
	if err != nil {
		t.Fatal(err)
	}
	expectEvent("client_joined", "connected")
	if first.Revision() != 31 {
		t.Fatalf("selected revision %d", first.Revision())
	}
	first.ConfirmWelcome()
	if !first.Suspend() {
		t.Fatal("can't suspend stream")
	}
	expectEvent("client_changed", "suspended")
	hello.ReconnectToken = first.WelcomeClient().ReconnectToken
	wrong := principal
	wrong.Local = false
	if _, err := s.ConnectStream(ctx, wrong, hello); err == nil {
		t.Fatal("accepted reconnect from a different principal")
	}
	second, err := s.ConnectStream(ctx, principal, hello)
	if err != nil {
		t.Fatal(err)
	}
	if second.Stream() != first.Stream() || !second.WelcomeClient().Resumed || second.WelcomeClient().ReconnectToken == hello.ReconnectToken {
		t.Fatal("resume did not preserve the stream and rotate the token")
	}
	expectEvent("client_changed", "connected")
	second.ConfirmWelcome()
	first.Close()
	if second.Stream().isClosed() {
		t.Fatal("stale connection closed the resumed stream")
	}
	second.Suspend()
	if _, err := s.ConnectStream(ctx, principal, hello); err == nil {
		t.Fatal("accepted a retired reconnect token")
	}
}
