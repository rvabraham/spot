package server

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/rvabraham/spot/server/internal/netapi"
	"github.com/rvabraham/spot/server/sdk/apitypes"
)

type ClientActionError netapi.CodeError

func (e *ClientActionError) Error() string                 { return (*netapi.CodeError)(e).Error() }
func (e *ClientActionError) Unwrap() error                 { return (*netapi.CodeError)(e).Unwrap() }
func (e *ClientActionError) ErrorCode() apitypes.ErrorCode { return (*netapi.CodeError)(e).ErrorCode() }

func actionErrorf(code apitypes.ErrorCode, format string, args ...any) error {
	return &ClientActionError{Code: code, Err: fmt.Errorf(format, args...)}
}

type actionServer struct {
	Name string `json:"name"`
	ID   string `json:"id"`
}

type clientActionInput struct {
	Name      string             `json:"action"`
	Args      json.RawMessage    `json:"args"`
	SessionID apitypes.SessionID `json:"session_id"`
	BlockID   apitypes.BlockID   `json:"block_id"`
	Origin    string             `json:"origin"`
	Server    string             `json:"server"`
	Servers   []actionServer     `json:"servers"`
}

type clientActionOutput struct {
	Result        any   `json:"result,omitempty"`
	ClientActions []any `json:"client_actions"`
}

func decodeClientActionInput(raw json.RawMessage) (clientActionInput, error) {
	var in clientActionInput
	if err := decodeAPIObject(raw, &in); err != nil {
		return in, err
	}
	if in.Name == "" || in.Origin == "script" || in.SessionID.IsZero() && !in.BlockID.IsZero() {
		return in, actionErrorf("bad_request", "invalid action, origin or target")
	}
	in.Args = bytes.TrimSpace(in.Args)
	if bytes.Equal(in.Args, []byte("null")) {
		in.Args = nil
	}
	if len(in.Args) > 0 && in.Args[0] != '{' {
		return in, actionErrorf("bad_request", "args must be an object")
	}
	return in, validateActionServers(in)
}

func validateActionServers(in clientActionInput) error {
	names := make(map[string]bool, len(in.Servers))
	for _, server := range in.Servers {
		if server.Name == "" || server.ID == "" || names[server.Name] {
			return actionErrorf("bad_request", "invalid servers")
		}
		names[server.Name] = true
	}
	if in.Server != "" && (!names[in.Server] || strings.Contains(in.Name, ".")) {
		return actionErrorf("bad_request", "invalid server for action")
	}
	return nil
}

func (s *Stream) serveClientAction(ctx context.Context, raw json.RawMessage) (clientActionOutput, error) {
	in, err := decodeClientActionInput(raw)
	if err != nil {
		return clientActionOutput{}, err
	}
	return s.clientAction(ctx, in)
}

// ? Only block actions have an execution runtime in the clean fixture.
func (s *Stream) clientAction(ctx context.Context, in clientActionInput) (clientActionOutput, error) {
	if in.Server != "" {
		return clientActionOutput{}, actionErrorf("not_supported", "configured action execution is unavailable")
	}
	action, ok := s.server.findBlockAction(in.Name)
	if !ok {
		return clientActionOutput{}, actionErrorf("not_found", "unknown action %s", in.Name)
	}
	return s.callBlockAction(ctx, in, action)
}

func (s *Stream) callBlockAction(ctx context.Context, in clientActionInput, action blockAction) (clientActionOutput, error) {
	if in.SessionID.IsZero() {
		return clientActionOutput{}, actionErrorf("bad_request", "session_id is required")
	}
	sess, err := s.allowedSession(in.SessionID)
	if err != nil {
		return clientActionOutput{}, err
	}
	if in.BlockID.IsZero() {
		in.BlockID = sess.FocusedPlace().BlockID
	}
	if in.BlockID.IsZero() {
		return clientActionOutput{}, actionErrorf("conflict", "no focused block")
	}
	if action.preset {
		if len(in.Args) > 0 {
			return clientActionOutput{}, actionErrorf("bad_request", "block action does not take args")
		}
		in.Args = action.args
	}
	if len(in.Args) == 0 {
		in.Args = json.RawMessage("{}")
	}
	out, err := s.server.blocks.method(ctx, BlockMethodInput{SessionID: in.SessionID, BlockID: in.BlockID, Method: action.method, Args: in.Args}, action.creator)
	if err != nil {
		return clientActionOutput{}, err
	}
	return clientActionOutput{Result: out, ClientActions: []any{}}, nil
}

func (s *Server) findBlockAction(name string) (blockAction, bool) {
	for _, action := range s.buildBlockActions() {
		if action.Name == name {
			return action, true
		}
	}
	return blockAction{}, false
}
