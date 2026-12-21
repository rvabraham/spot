package server

import (
	"context"
	"encoding/json"

	"github.com/rvabraham/spot/server/internal/session"
	"github.com/rvabraham/spot/server/sdk/apitypes"
)

type setSessionLabelInput struct {
	SessionID apitypes.SessionID `json:"session_id"`
	Label     apitypes.Label     `json:"label"`
}

type closeSessionWindowInput struct {
	SessionID apitypes.SessionID `json:"session_id"`
	WindowID  apitypes.WindowID  `json:"window_id"`
	Undoable  bool               `json:"undoable"`
}

type sessionMethodOutput struct {
	Revision uint64 `json:"revision"`
}

type sessionMethodHandler struct {
	sessions *Sessions
	name     string
	invoke   func(context.Context, *session.Session, json.RawMessage) (uint64, error)
}

func registerSessionMethod[T any](router *Router, sessions *Sessions, name string, action func(context.Context, *session.Session, T) (uint64, error)) {
	h := &sessionMethodHandler{sessions, name, func(ctx context.Context, sess *session.Session, raw json.RawMessage) (uint64, error) {
		var in T
		if err := decodeAPIObject(raw, &in); err != nil {
			return 0, err
		}
		return action(ctx, sess, in)
	}}
	router.methods[name] = apiMethod{handler: h.ServeAPI, ordered: true, describe: h.MethodDesc}
}

func (h *sessionMethodHandler) MethodDesc() HelpMethod { return methodDescription(h.name, false) }

func (h *sessionMethodHandler) ServeAPI(ctx context.Context, raw json.RawMessage) (any, error) {
	id, err := decodeSessionMethodArgs(raw)
	if err != nil {
		return nil, err
	}
	return h.sessions.serveSessionMethod(ctx, id, raw, h.invoke)
}

func decodeSessionMethodArgs(raw json.RawMessage) (apitypes.SessionID, error) {
	var in SessionAttachInput
	if err := json.Unmarshal(raw, &in); err != nil {
		return in.SessionID, actionErrorf("bad_request", "%v", err)
	}
	if in.SessionID.IsZero() {
		return in.SessionID, actionErrorf("bad_request", "session_id is required")
	}
	return in.SessionID, nil
}

// ? Clean methods call session mutations directly; native methods use typed action admission.
func (s *Sessions) serveSessionMethod(ctx context.Context, id apitypes.SessionID, raw json.RawMessage, invoke func(context.Context, *session.Session, json.RawMessage) (uint64, error)) (sessionMethodOutput, error) {
	sess, ok := s.Lookup(id)
	if !ok {
		return sessionMethodOutput{}, &SessionNotFoundError{SessionID: id}
	}
	revision, err := invoke(ctx, sess, raw)
	return sessionMethodOutput{Revision: revision}, err
}
