package netapi

import (
	"context"
	"errors"
	"testing"
)

func TestTypedHandler(t *testing.T) {
	type input struct {
		Value int `json:"value"`
	}
	h := TypedHandler("test", "Echo the value.", func(_ context.Context, in input) (int, error) { return in.Value, nil })
	ctx := context.Background()
	got, err := h.ServeAPI(ctx, &Request{Method: "test", Args: []byte(`{"value":42}`)})
	if err != nil || got != 42 {
		t.Fatalf("result = %v, %v", got, err)
	}
	for _, raw := range []string{`{"unknown":1}`, `{} {}`, `[]`} {
		if _, err := h.ServeArgs(ctx, []byte(raw)); !errors.Is(err, &InvalidRequestError{}) {
			t.Fatalf("%s: %v", raw, err)
		}
	}
	var missing *MethodNotFoundError
	if _, err := h.ServeAPI(ctx, &Request{Method: "other"}); !errors.As(err, &missing) {
		t.Fatalf("wrong route: %v", err)
	}
	var router Router
	router.Handle("test", OrderedHandler(LocalHandler(h)))
	descs := router.MethodDesc()
	if len(descs) != 1 || !descs[0].Local || !descs[0].Ordered || descs[0].Input.Properties["value"].Type != "integer" || descs[0].Output.Type != "integer" {
		t.Fatalf("unexpected descriptors: %+v", descs)
	}
	if base := h.MethodDesc()[0]; base.Local || base.Ordered {
		t.Fatal("wrappers mutated the underlying descriptor")
	}
}

func TestOrderedGateAndTurn(t *testing.T) {
	var gate OrderedGate
	ctx := context.Background()
	if err := gate.Acquire(ctx); err != nil {
		t.Fatal(err)
	}
	canceled, cancel := context.WithCancel(ctx)
	cancel()
	if err := gate.Acquire(canceled); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled acquire: %v", err)
	}
	ctx, turn := WithOrderedTurn(ctx, "two", "one", func(*OrderedTurn) { gate.Release() })
	if after, ok := OrderedAfter(ctx); !ok || after != "one" || turn.ID() != "two" {
		t.Fatalf("invalid turn: after=%q, id=%q", after, turn.ID())
	}
	if !ReleaseOrderedTurn(ctx) || ReleaseOrderedTurn(ctx) || !turn.Finish() {
		t.Fatal("turn released more than once")
	}
}
