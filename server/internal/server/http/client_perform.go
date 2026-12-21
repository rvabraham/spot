package http

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/rvabraham/spot/server/internal/netapi/control"
	"github.com/rvabraham/spot/server/sdk/apitypes"
)

type directedPerform struct {
	ctx     context.Context
	payload json.RawMessage
}

type clientPerformQueue struct {
	ctx     context.Context
	events  chan<- directedPerform
	mu      sync.Mutex
	waiting []chan struct{}
}

func (q *clientPerformQueue) admit() (chan struct{}, bool) {
	q.mu.Lock()
	defer q.mu.Unlock()
	if len(q.waiting) >= 17 || q.ctx.Err() != nil {
		return nil, false
	}
	slot := make(chan struct{})
	if len(q.waiting) == 0 {
		close(slot)
	}
	q.waiting = append(q.waiting, slot)
	return slot, true
}

func (q *clientPerformQueue) leave(slot chan struct{}) {
	q.mu.Lock()
	defer q.mu.Unlock()
	i := slices.Index(q.waiting, slot)
	q.waiting = slices.Delete(q.waiting, i, i+1)
	if i == 0 && len(q.waiting) > 0 {
		close(q.waiting[0])
	}
}

type performArgs struct {
	ClientID  string          `json:"client_id"`
	Action    string          `json:"action"`
	Args      json.RawMessage `json:"args,omitempty"`
	Origin    string          `json:"origin,omitempty"`
	SessionID string          `json:"session_id,omitempty"`
	BlockID   string          `json:"block_id,omitempty"`
	TimeoutMS *int            `json:"timeout_ms,omitempty"`
}

type performError struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

func (e *performError) Error() string { return e.Code + ": " + e.Message }

type performReply struct {
	CallID string          `json:"call_id"`
	Result json.RawMessage `json:"result"`
	Error  *performError   `json:"error"`
}

type pendingPerform struct {
	clientID string
	reply    chan performReply
}

// ? The fixture validates the action name and argument object, not its declared schema.
func (s *SessionControl) performAction(ctx context.Context, req performArgs) (value any, err error) {
	scope, _ := ctx.Value(connectionKey{}).(*connectionScope)
	if scope == nil {
		return nil, errors.New("control connection required")
	}
	args := bytes.TrimSpace(req.Args)
	if req.ClientID == "" || req.Action == "" || len(req.Action) > 256 || req.TimeoutMS != nil && *req.TimeoutMS < 0 || len(args) > 0 && args[0] != '{' {
		return nil, errors.New("bad_request: invalid perform request")
	}
	if req.ClientID == scope.id {
		return nil, errors.New("client_unavailable: cannot perform on this connection")
	}
	var requester fixtureClient
	var target *clientPerformQueue
	var actions []declaredAction
	for _, client := range s.fixture.clientsFor(apitypes.SessionID{}, false) {
		if client.ID == scope.id {
			requester = client
		}
		if client.ID == req.ClientID {
			target, actions = client.perform, client.actions
		}
	}
	if target == nil {
		return nil, errors.New("not_found: client")
	}
	defer func() {
		event := map[string]any{"client_id": req.ClientID, "action": req.Action, "requester": requester, "outcome": "performed"}
		if err != nil {
			event["outcome"] = "failed"
			event["error"] = map[string]string{"code": stringsCode(err), "message": err.Error()}
		}
		_, _ = s.events.Publish("client_performed", event)
	}()
	if len(actions) > 0 && !slices.ContainsFunc(actions, func(a declaredAction) bool { return a.Name == req.Action }) {
		return nil, errors.New("not_supported: unknown client action")
	}
	slot, ok := target.admit()
	if !ok {
		return nil, errors.New("client_unavailable: perform queue unavailable")
	}
	defer target.leave(slot)
	defer control.StartWait(ctx)()
	control.ReleaseOrderedTurn(ctx)
	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case <-target.ctx.Done():
		return nil, errors.New("client_unavailable: client disconnected")
	case <-slot:
	}
	timeout := 10 * time.Second
	if req.TimeoutMS != nil {
		timeout = time.Duration(min(*req.TimeoutMS, 30000)) * time.Millisecond
	}
	if req.Origin == "" {
		req.Origin = "api"
	}
	var id [16]byte
	if _, err := rand.Read(id[:]); err != nil {
		return nil, err
	}
	callID := hex.EncodeToString(id[:])
	pending := &pendingPerform{clientID: req.ClientID, reply: make(chan performReply, 1)}
	f := &s.fixture
	f.mu.Lock()
	if f.pending == nil {
		f.pending = make(map[string]*pendingPerform)
	}
	f.pending[callID] = pending
	f.mu.Unlock()
	defer func() { f.mu.Lock(); delete(f.pending, callID); f.mu.Unlock() }()
	payload, err := json.Marshal(struct {
		CallID    string          `json:"call_id"`
		Action    string          `json:"action"`
		Args      json.RawMessage `json:"args,omitempty"`
		Origin    string          `json:"origin"`
		SessionID string          `json:"session_id,omitempty"`
		BlockID   string          `json:"block_id,omitempty"`
		Requester fixtureClient   `json:"requester"`
	}{callID, req.Action, req.Args, req.Origin, req.SessionID, req.BlockID, requester})
	if err != nil {
		return nil, err
	}
	callCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	select {
	case target.events <- directedPerform{callCtx, payload}:
	case <-target.ctx.Done():
		return nil, errors.New("client_unavailable: client disconnected")
	case <-callCtx.Done():
		return nil, errors.New("timeout: client perform")
	}
	select {
	case <-target.ctx.Done():
		return nil, errors.New("client_unavailable: client disconnected")
	case <-callCtx.Done():
		return nil, errors.New("timeout: client perform")
	case reply := <-pending.reply:
		if reply.Error != nil {
			return nil, reply.Error
		}
		result := map[string]any{"performed_by": req.ClientID}
		if !bytes.Equal(bytes.TrimSpace(reply.Result), []byte("null")) {
			result["result"] = reply.Result
		}
		return result, nil
	}
}

func stringsCode(err error) string {
	if code, _, ok := strings.Cut(err.Error(), ":"); ok {
		return code
	}
	return "internal"
}

func (f *fixtureState) replyPerform(ctx context.Context, req performReply) (any, error) {
	scope, _ := ctx.Value(connectionKey{}).(*connectionScope)
	if scope == nil {
		return nil, errors.New("control connection required")
	}
	if req.CallID == "" || (req.Error == nil) == (req.Result == nil) {
		return nil, errors.New("bad_request: expected call_id and one of result or error")
	}
	if req.Error != nil {
		if req.Error.Code == "" {
			req.Error.Code = "internal"
		}
		if msg := req.Error.Message; len(msg) > 4096 {
			end := 4093
			for end > 0 && !utf8.RuneStart(msg[end]) {
				end--
			}
			req.Error.Message = msg[:end] + "…"
		}
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	pending := f.pending[req.CallID]
	if pending == nil || pending.clientID != scope.id {
		return nil, errors.New("not_found: pending call")
	}
	delete(f.pending, req.CallID)
	pending.reply <- req
	return struct{}{}, nil
}
