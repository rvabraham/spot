package control

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
)

type Request struct {
	Type    string          `json:"type"`
	ID      string          `json:"id"`
	Method  string          `json:"method"`
	Payload json.RawMessage `json:"payload"`
}

func decodeRequest(data []byte) (Request, error) {
	var r Request
	if err := json.Unmarshal(data, &r); err != nil {
		return r, &ProtocolError{message: fmt.Sprintf("decoding control request: %v", err)}
	}
	switch {
	case r.Type == "":
		return r, &ProtocolError{message: "control message type is required"}
	case r.Type != "request":
		return r, &ProtocolError{message: "control message type must be request"}
	case r.ID == "":
		return r, &ProtocolError{message: "control request id is required"}
	case r.Method == "":
		return r, &ProtocolError{message: "control request method is required"}
	}
	return r, nil
}

type Response struct {
	Data       []byte
	AfterWrite func(context.Context)
}

type Event struct {
	Data []byte
}

type Config struct {
	Protocol        string
	MaxMessageBytes int
	Initialize      func(context.Context, []byte) (context.Context, Welcome, error)
}

type Welcome struct {
	Data     []byte
	Close    func(error)
	Confirm  func()
	Open     func(context.Context)
	Dispatch func(context.Context, Request) (Response, error)
	Ordered  func(string) bool
	Events   func(context.Context, func(Event) error) error
}

type dispatcher struct {
	Welcome
}

func newDispatcher(w Welcome) dispatcher { return dispatcher{w} }

func (d dispatcher) handleRequest(ctx context.Context, request Request) (Response, error) {
	if err := ctx.Err(); err != nil {
		return Response{}, err
	}
	if d.Dispatch == nil {
		return Response{}, errors.New("control dispatch unavailable")
	}
	return d.Dispatch(ctx, request)
}
