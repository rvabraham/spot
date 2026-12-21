package server

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"testing"

	"github.com/rvabraham/spot/server/internal/session"
)

func TestClientKeymapAndBlockAction(t *testing.T) {
	ctx := context.Background()
	creator := session.NewCreator("test.app", func(context.Context, session.BlockRecord) (session.BlockImplementation, error) {
		return apiFixtureBlock{}, nil
	}, session.CreatorInfo{}, nil, session.CreatorAPIDescriptor{
		"inspect": json.RawMessage(`{"actions":[{"name":"details","title":"Details","args":{"full":true}}]}`),
	})
	s := NewConfig(Config{Creators: []*session.Creator{creator}})
	defer s.Close()
	sess, err := s.sessions.create()
	if err != nil {
		t.Fatal(err)
	}
	block, err := sess.NewBlock(ctx, "test.app.Sample")
	if err != nil {
		t.Fatal(err)
	}
	stream, err := s.NewStream(ctx, StreamPrincipal{ClientID: "client:11111111-2222-3333-4444-555555555555"})
	if err != nil {
		t.Fatal(err)
	}
	call := func(method, body string) (any, error) {
		return stream.APIHandler().ServeAPI(ctx, Request{Method: method, Payload: json.RawMessage(body)})
	}
	value, err := call("client.keymap", `{"actions":[{"name":"local.action","kind":"client"}],"defaults":[{"name":"base","bindings":[{"keys":["ctrl+i"],"action":"old"}]}],"overrides":[{"name":"user","removals":[{"keys":["ctrl+i"]}],"bindings":[{"keys":["ctrl+i"],"action":"test.app.details"}]}]}`)
	if err != nil {
		t.Fatal(err)
	}
	keymap := value.(clientKeymapOutput)
	if len(keymap.Bindings) != 1 || keymap.Bindings[0].Action != "test.app.details" || keymap.Bindings[0].Source != "user" {
		t.Fatalf("bindings = %+v", keymap.Bindings)
	}
	if keymap.Actions == nil || !slices.ContainsFunc(*keymap.Actions, func(a clientActionDescription) bool { return a.Name == "test.app.details" && a.Title == "Details" }) {
		t.Fatalf("actions = %+v", keymap.Actions)
	}
	inspect, err := call("client.inspect", fmt.Sprintf(`{"client_id":%q}`, stream.Principal().ClientID))
	if err != nil {
		t.Fatal(err)
	}
	declared := inspect.(ClientInspectOutput).Actions
	if len(declared) != 1 || string(declared[0]) != `{"name":"local.action","kind":"client"}` {
		t.Fatalf("declared = %s", declared)
	}
	if _, err := call("session.attach", fmt.Sprintf(`{"session_id":%q}`, sess.ID())); err != nil {
		t.Fatal(err)
	}
	body := fmt.Sprintf(`{"action":"test.app.details","session_id":%q,"block_id":%q}`, sess.ID(), block.ID())
	value, err = call("client.action", body)
	if err != nil || value.(clientActionOutput).Result != "inspect" {
		t.Fatalf("action = %+v, %v", value, err)
	}
}
