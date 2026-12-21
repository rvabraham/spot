package netapi

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
)

type Handler interface {
	ServeAPI(context.Context, *Request) (any, error)
}

type HandlerFunc func(context.Context, *Request) (any, error)

func (f HandlerFunc) ServeAPI(ctx context.Context, req *Request) (any, error) {
	return f(ctx, req)
}

type Request struct {
	Method      string
	Args        json.RawMessage
	ID          string
	WaitTracker WaitTracker
}

type WaitTracker struct {
	StartWait func(string) bool
	EndWait   func(string)
}

func (r *Request) StartWait() func() {
	if r.WaitTracker.StartWait == nil || r.WaitTracker.EndWait == nil || !r.WaitTracker.StartWait(r.ID) {
		return noWait
	}
	id, end := r.ID, r.WaitTracker.EndWait
	return func() { end(id) }
}

func noWait() {}

type InvalidRequestError struct{ Err error }

func (e *InvalidRequestError) Error() string { return "bad_request: " + e.Err.Error() }
func (e *InvalidRequestError) Unwrap() error { return e.Err }
func (e *InvalidRequestError) Is(target error) bool {
	_, ok := target.(*InvalidRequestError)
	return ok
}

func DecodeArgs(raw json.RawMessage, out any) error {
	raw = bytes.TrimSpace(raw)
	if len(raw) == 0 {
		raw = []byte("{}")
	}
	if raw[0] != '{' {
		return &InvalidRequestError{errors.New("expected an object")}
	}
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(out); err != nil {
		return &InvalidRequestError{err}
	}
	if err := decoder.Decode(new(any)); err != io.EOF {
		return &InvalidRequestError{errors.New("trailing JSON")}
	}
	return nil
}

type MethodNotFoundError struct{ Method string }

func (e *MethodNotFoundError) Error() string {
	return fmt.Sprintf("netapi: no handler for method %q", e.Method)
}

type typedHandler[In, Out any] struct {
	desc MethodDesc
	fn   func(context.Context, In) (Out, error)
}

func TypedHandler[In, Out any](method, description string, fn func(context.Context, In) (Out, error), overrides ...SchemaOverride) *typedHandler[In, Out] {
	return &typedHandler[In, Out]{MethodDesc{Method: method, Description: description, Input: MustSchema[In](overrides...), Output: MustSchema[Out](overrides...)}, fn}
}

func (h *typedHandler[In, Out]) MethodDesc() []MethodDesc { return []MethodDesc{h.desc} }

func (h *typedHandler[In, Out]) ServeAPI(ctx context.Context, req *Request) (any, error) {
	if req.Method != h.desc.Method {
		return nil, &MethodNotFoundError{req.Method}
	}
	var in In
	if err := DecodeArgs(req.Args, &in); err != nil {
		return nil, err
	}
	if v, ok := any(&in).(interface{ Validate() error }); ok {
		if err := v.Validate(); err != nil {
			return nil, &InvalidRequestError{err}
		}
	}
	return h.fn(ctx, in)
}

func (h *typedHandler[In, Out]) ServeArgs(ctx context.Context, args json.RawMessage) (any, error) {
	return h.ServeAPI(ctx, &Request{Method: h.desc.Method, Args: args})
}
