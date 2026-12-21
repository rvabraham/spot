package onboarding

import (
	"bytes"
	"context"
	"errors"
	"testing"

	"github.com/rvabraham/spot/server/internal/netapi"
)

func TestStateTransitionsAndSnapshot(t *testing.T) {
	ctx := context.Background()
	creator := Creator{}
	block, err := creator.Create([]byte(`{"step":"welcome"}`))
	if err != nil {
		t.Fatal(err)
	}
	var events []State
	block.Emitter(func(state State) { events = append(events, state) })
	for _, check := range []struct {
		method, args string
		want         State
	}{
		{"state", "{}", State{0, "welcome"}},
		{"set_step", `{"step":"welcome"}`, State{0, "welcome"}},
		{"set_step", `{"step":"migrate"}`, State{1, "migrate"}},
		{"set_step", `{"step":""}`, State{2, ""}},
	} {
		got, err := block.CallAPI(ctx, check.method, []byte(check.args))
		if err != nil || got != check.want {
			t.Fatalf("%s %s: got %v, %v; want %v", check.method, check.args, got, err, check.want)
		}
	}
	if len(events) != 2 || events[0] != (State{1, "migrate"}) || events[1] != (State{2, ""}) {
		t.Fatalf("step_changed: %v", events)
	}
	if _, err := block.CallAPI(ctx, "set_step", []byte("{}")); !errors.Is(err, &netapi.InvalidRequestError{}) {
		t.Fatalf("missing required step: %v", err)
	}
	var snapshot bytes.Buffer
	if err := block.Snapshot(ctx, &snapshot); err != nil {
		t.Fatal(err)
	}
	restored, err := creator.Create(nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := restored.RestoreSnapshot(ctx, &snapshot); err != nil {
		t.Fatal(err)
	}
	if got := restored.stateAPI(); got != (State{2, ""}) {
		t.Fatalf("restored state: %v", got)
	}
}
