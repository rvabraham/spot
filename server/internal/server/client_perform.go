package server

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"slices"
	"sync"
	"time"

	"github.com/rvabraham/spot/server/sdk/apitypes"
)

type performQueue struct {
	mu      sync.Mutex
	waiting []chan struct{}
}

func (q *performQueue) admit() (chan struct{}, bool) {
	q.mu.Lock()
	defer q.mu.Unlock()
	if len(q.waiting) >= 16 {
		return nil, false
	}
	turn := make(chan struct{})
	if len(q.waiting) == 0 {
		close(turn)
	}
	q.waiting = append(q.waiting, turn)
	return turn, true
}

func (q *performQueue) leave(turn chan struct{}) {
	q.mu.Lock()
	defer q.mu.Unlock()
	index := slices.Index(q.waiting, turn)
	if index < 0 {
		return
	}
	q.waiting = slices.Delete(q.waiting, index, index+1)
	if index == 0 && len(q.waiting) != 0 {
		close(q.waiting[0])
	}
}

type requestingStreamKey struct{}

type clientPerformInput struct {
	ClientID  string          `json:"client_id"`
	Action    string          `json:"action"`
	Args      json.RawMessage `json:"args"`
	Origin    string          `json:"origin"`
	SessionID string          `json:"session_id"`
	BlockID   string          `json:"block_id"`
	TimeoutMS *int            `json:"timeout_ms"`
}

type clientPerformOutput struct {
	PerformedBy string          `json:"performed_by"`
	Result      json.RawMessage `json:"result,omitempty"`
}

type clientPerformRequest struct {
	CallID    string          `json:"call_id"`
	Action    string          `json:"action"`
	Args      json.RawMessage `json:"args,omitempty"`
	Origin    string          `json:"origin"`
	SessionID string          `json:"session_id,omitempty"`
	BlockID   string          `json:"block_id,omitempty"`
	Requester ClientView      `json:"requester"`
}

func (s *Server) registerClientPerform() {
	s.router.methods["client.perform"] = apiMethod{handler: typedHandler(s.serveClientPerform)}
}

func (s *Server) serveClientPerform(ctx context.Context, in clientPerformInput) (clientPerformOutput, error) {
	var out clientPerformOutput
	requester, _ := ctx.Value(requestingStreamKey{}).(*Stream)
	if requester == nil || requester.server != s {
		return out, actionErrorf("not_supported", "a control connection is required")
	}
	if in.ClientID == "" || in.Action == "" || len(in.Action) > 256 || in.TimeoutMS != nil && *in.TimeoutMS < 0 {
		return out, actionErrorf("bad_request", "invalid perform request")
	}
	if args := bytes.TrimSpace(in.Args); len(args) != 0 && args[0] != '{' {
		return out, actionErrorf("bad_request", "args must be an object")
	}
	target := s.streams.lookup(in.ClientID)
	if target == nil {
		return out, &ClientNotFoundError{ClientID: in.ClientID}
	}
	return target.perform(ctx, requester, in)
}

// ? The fixture has no client action schema registry to consult.
func (s *Stream) checkPerformRequest(requester *Stream) error {
	if s == requester || !s.available() {
		return actionErrorf("client_unavailable", "%s is not available for perform", s.displayName())
	}
	return nil
}

// ? The fixture uses its client info fields rather than the native principal's display formatter.
func (s *Stream) displayName() string {
	view := s.clientView()
	if view.Info.Label != "" {
		return view.Info.Label
	}
	if view.Info.Name != "" {
		if view.Info.Version != "" {
			return view.Info.Name + " " + view.Info.Version
		}
		return view.Info.Name
	}
	return view.ClientID
}

func (s *Stream) perform(ctx context.Context, requester *Stream, in clientPerformInput) (out clientPerformOutput, err error) {
	defer func() { s.reportPerformed(requester, in.Action, err) }()
	if err := s.checkPerformRequest(requester); err != nil {
		return out, err
	}
	turn, ok := s.performs.admit()
	if !ok {
		return out, actionErrorf("client_unavailable", "perform queue is full")
	}
	defer s.performs.leave(turn)
	select {
	case <-requester.ctx.Done():
		return out, requester.ctx.Err()
	case <-ctx.Done():
		return out, ctx.Err()
	case <-s.ctx.Done():
		return out, actionErrorf("client_unavailable", "client disconnected")
	case <-turn:
	}
	timeout := 10 * time.Second
	if in.TimeoutMS != nil {
		timeout = time.Duration(min(*in.TimeoutMS, 30000)) * time.Millisecond
	}
	if in.Origin == "" {
		in.Origin = "api"
	}
	callCtx, stop := context.WithTimeout(ctx, timeout)
	defer stop()
	id, reply := s.pending.addChecked(callCtx, true, nil, nil)
	defer s.removePending(id)
	payload := clientPerformRequest{id, in.Action, in.Args, in.Origin, in.SessionID, in.BlockID, requester.clientView()}
	if err := s.sendEventOnConn("client_perform_requested", payload); err != nil {
		return out, err
	}
	select {
	case <-requester.ctx.Done():
		return out, requester.ctx.Err()
	case <-s.ctx.Done():
		return out, actionErrorf("client_unavailable", "client disconnected")
	case <-callCtx.Done():
		if ctx.Err() != nil {
			return out, ctx.Err()
		}
		return out, actionErrorf("timeout", "client perform timed out")
	case answer := <-reply:
		if answer.err != nil {
			return out, answer.err
		}
		out.PerformedBy = s.principal.ClientID
		if !bytes.Equal(bytes.TrimSpace(answer.result), []byte("null")) {
			out.Result = answer.result
		}
		return out, nil
	}
}

func (s *Stream) sendEventOnConn(kind string, payload any) error {
	encoded, err := json.Marshal(map[string]any{"type": kind, "payload": payload})
	if err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed || s.suspended || s.eventErr != nil {
		return actionErrorf("client_unavailable", "client cannot receive events")
	}
	s.queueEventLocked(kind, encoded)
	return s.eventErr
}

func (s *Stream) reportPerformed(requester *Stream, action string, err error) {
	payload := map[string]any{"client_id": s.principal.ClientID, "action": action, "requester": requester.clientView(), "outcome": "performed"}
	if err != nil {
		code := apitypes.ErrorCode("internal")
		var coded interface{ ErrorCode() apitypes.ErrorCode }
		if errors.As(err, &coded) {
			code = coded.ErrorCode()
		}
		payload["outcome"] = "failed"
		payload["error"] = clientReplyError{Code: code, Message: err.Error()}
	}
	s.server.emitEvent(map[string]any{"type": "client_performed", "payload": payload})
}
