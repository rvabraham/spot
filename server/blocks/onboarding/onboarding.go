package onboarding

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"sync"

	"github.com/rvabraham/spot/server/internal/netapi"
	"github.com/rvabraham/spot/server/internal/session"
)

const Name = "com.superlogical.onboarding"

type Options struct {
	Step string `json:"step,omitempty"`
}

type State struct {
	Generation uint64 `json:"generation"`
	Step       string `json:"step,omitempty"`
}

type setStepRequest struct {
	Step *string `json:"step"`
}

type handler interface {
	MethodDesc() []netapi.MethodDesc
	ServeArgs(context.Context, json.RawMessage) (any, error)
}

var api = map[string]handler{
	"state": netapi.TypedHandler("state", "Return the step the walkthrough is on.", func(ctx context.Context, _ struct{}) (State, error) {
		return ctx.Value(blockKey{}).(*Block).stateAPI(), nil
	}),
	"set_step": netapi.TypedHandler("set_step", "Move the walkthrough to another step. Emits step_changed when the step changes.", func(ctx context.Context, req setStepRequest) (State, error) {
		if req.Step == nil {
			return State{}, &netapi.InvalidRequestError{Err: fmt.Errorf("step is required")}
		}
		return ctx.Value(blockKey{}).(*Block).setStepAPI(*req.Step), nil
	}),
}

type blockKey struct{}

type Creator struct{}

func (Creator) Describe() session.CreatorInfo {
	return session.CreatorInfo{Title: "Onboarding"}
}

func (Creator) Flavors() map[string]session.CreatorFlavor {
	spec, _ := json.Marshal(netapi.MustSchema[Options]())
	return map[string]session.CreatorFlavor{Name + ".onboarding": {Title: "Onboarding", Spec: spec}}
}

func (Creator) DescribeAPI() session.CreatorAPIDescriptor {
	out := make(session.CreatorAPIDescriptor, len(api))
	for method, handler := range api {
		out[method], _ = json.Marshal(handler.MethodDesc()[0])
	}
	return out
}

func (Creator) Create(raw json.RawMessage) (*Block, error) {
	var opts Options
	if err := netapi.DecodeArgs(raw, &opts); err != nil {
		return nil, fmt.Errorf("onboarding options: %w", err)
	}
	return &Block{state: State{Step: opts.Step}}, nil
}

type Block struct {
	mu    sync.Mutex
	state State
	emit  func(State)
}

func (b *Block) Emitter(emit func(State)) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.emit = emit
}

func (b *Block) Close() error {
	b.Emitter(nil)
	return nil
}

func (b *Block) BlockInput(context.Context, string, json.RawMessage) error { return nil }

func (b *Block) CallAPI(ctx context.Context, method string, args json.RawMessage) (any, error) {
	handler := api[method]
	if handler == nil {
		return nil, &session.MethodNotFoundError{Method: method}
	}
	return handler.ServeArgs(context.WithValue(ctx, blockKey{}, b), args)
}

func (b *Block) stateAPI() State {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.state
}

func (b *Block) setStepAPI(step string) State {
	b.mu.Lock()
	defer b.mu.Unlock()
	if step != b.state.Step {
		b.state.Step = step
		b.state.Generation++
		if b.emit != nil {
			b.emit(b.state)
		}
	}
	return b.state
}

func (b *Block) Snapshot(_ context.Context, dst io.Writer) error {
	return json.NewEncoder(dst).Encode(b.stateAPI())
}

func (b *Block) RestoreSnapshot(_ context.Context, src io.Reader) error {
	state, err := readSavedState(src)
	if err != nil {
		return err
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	b.state = state
	return nil
}

func ValidateSnapshot(_ context.Context, data []byte) error {
	return json.Unmarshal(data, new(State))
}

func readSavedState(src io.Reader) (State, error) {
	var state State
	err := json.NewDecoder(src).Decode(&state)
	return state, err
}
