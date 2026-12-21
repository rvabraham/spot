package server

import (
	"context"
	"encoding/json"
	"fmt"
	"testing"
)

func TestClientKeyWithConnectionScript(t *testing.T) {
	ctx := context.Background()
	s := NewConfig(Config{})
	defer s.Close()
	sess, err := s.sessions.create()
	if err != nil {
		t.Fatal(err)
	}
	stream, err := s.NewStream(ctx, StreamPrincipal{ClientID: "client:script"})
	if err != nil {
		t.Fatal(err)
	}
	call := func(method, body string) (any, error) {
		return stream.APIHandler().ServeAPI(ctx, Request{Method: method, Payload: json.RawMessage(body)})
	}
	body := fmt.Sprintf(`{"session_id":%q,"key":{"key":"key_g","mods":"ctrl","consumed_mods":"","text":"","unshifted_codepoint":103,"composing":false,"action":"press"}}`, sess.ID())
	if _, err := call("client.key", body); err == nil {
		t.Fatal("unattached key was accepted")
	}
	if _, err := call("session.attach", fmt.Sprintf(`{"session_id":%q}`, sess.ID())); err != nil {
		t.Fatal(err)
	}
	value, err := call("client.set_script", `{"scripts":[{"source":"rex.bind('ctrl+g', function() return true end)"}]}`)
	if err != nil {
		t.Fatal(err)
	}
	if keys := value.(setClientScriptOutput).Bindings; len(keys) != 1 || keys[0] != "ctrl+g" {
		t.Fatalf("bindings = %v", keys)
	}
	for _, unload := range []bool{false, true} {
		if unload {
			if _, err := call("client.set_script", `{"scripts":[]}`); err != nil {
				t.Fatal(err)
			}
		}
		value, err := call("client.key", body)
		if err != nil || value != (clientKeyOutput{Handled: !unload}) {
			t.Fatalf("key dispatch after unload=%t: %v, %v", unload, value, err)
		}
	}
}
