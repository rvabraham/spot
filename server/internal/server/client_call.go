package server

import (
	"context"
	"encoding/json"
	"errors"
	"strconv"
	"sync"
	"unicode/utf8"

	"github.com/rvabraham/spot/server/sdk/apitypes"
)

type callReply struct {
	result json.RawMessage
	err    error
}

type pendingCall struct {
	reply   chan callReply
	perform bool
	done    <-chan struct{}
	check   func(json.RawMessage) error
	admit   func(bool) bool
}

type pendingCalls struct {
	mu    sync.Mutex
	last  uint64
	calls map[string]pendingCall
}

func (p *pendingCalls) add(perform bool) (string, <-chan callReply) {
	return p.addChecked(context.Background(), perform, nil, nil)
}

func (p *pendingCalls) addChecked(ctx context.Context, perform bool, check func(json.RawMessage) error, admit func(bool) bool) (string, <-chan callReply) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.last++
	id := strconv.FormatUint(p.last, 10)
	reply := make(chan callReply, 1)
	if p.calls == nil {
		p.calls = make(map[string]pendingCall)
	}
	p.calls[id] = pendingCall{reply, perform, ctx.Done(), check, admit}
	return id, reply
}

// ? The reply payload uses encoding/json rather than the native jsontext value.
func (p *pendingCalls) take(id string, result json.RawMessage, replyErr error) (pendingCall, bool, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	call, exists := p.calls[id]
	if !exists {
		return pendingCall{}, false, nil
	}
	select {
	case <-call.done:
		return pendingCall{}, false, nil
	default:
	}
	if call.check != nil && replyErr == nil && len(result) != 0 {
		if err := call.check(result); err != nil {
			return pendingCall{}, false, err
		}
	}
	if call.admit != nil && !call.admit(replyErr == nil && len(result) != 0) {
		return pendingCall{}, false, nil
	}
	delete(p.calls, id)
	return call, true, nil
}

func (s *Stream) removePending(id string) {
	s.pending.remove(id)
}

func (p *pendingCalls) remove(id string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	delete(p.calls, id)
}

func (p *pendingCalls) abandon(id string, reply <-chan callReply) (callReply, bool) {
	p.mu.Lock()
	_, exists := p.calls[id]
	delete(p.calls, id)
	p.mu.Unlock()
	if exists {
		return callReply{}, false
	}
	return <-reply, true
}

type clientReplyError struct {
	Code    apitypes.ErrorCode `json:"code"`
	Message string             `json:"message"`
}

type clientReplyInput struct {
	CallID string            `json:"call_id"`
	Result json.RawMessage   `json:"result"`
	Error  *clientReplyError `json:"error"`
}

func decodeClientReplyInput(raw json.RawMessage) (clientReplyInput, error) {
	var in clientReplyInput
	if err := decodeAPIObject(raw, &in); err != nil {
		return in, err
	}
	if in.CallID == "" || (in.Result == nil) == (in.Error == nil) {
		return in, actionErrorf("bad_request", "expected call_id and exactly one of result or error")
	}
	if in.Error != nil {
		if in.Error.Code == "" {
			in.Error.Code = "internal"
		}
		if msg := in.Error.Message; len(msg) > 4096 {
			end := 4093
			for !utf8.RuneStart(msg[end]) {
				end--
			}
			in.Error.Message = msg[:end] + "…"
		}
	}
	return in, nil
}

func (s *Stream) serveClientReply(raw json.RawMessage) (struct{}, error) {
	in, err := decodeClientReplyInput(raw)
	if err != nil {
		return struct{}{}, err
	}
	var replyErr error
	if in.Error != nil {
		replyErr = &ClientActionError{Code: in.Error.Code, Err: errors.New(in.Error.Message)}
	}
	call, ok, err := s.pending.take(in.CallID, in.Result, replyErr)
	if err != nil {
		return struct{}{}, err
	}
	if !ok {
		return struct{}{}, actionErrorf("not_found", "pending call not found")
	}
	call.reply <- callReply{result: in.Result, err: replyErr}
	return struct{}{}, nil
}
