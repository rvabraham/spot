package server

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"sync"
	"time"
)

type PromptItem struct {
	ID       string `json:"id"`
	Title    string `json:"title"`
	Subtitle string `json:"subtitle,omitempty"`
	Icon     string `json:"icon,omitempty"`
	Detail   string `json:"detail,omitempty"`
	Selected bool   `json:"selected,omitempty"`
}

type Prompt struct {
	Kind        string       `json:"kind"`
	Title       string       `json:"title"`
	Placeholder string       `json:"placeholder,omitempty"`
	Value       string       `json:"value,omitempty"`
	Confirm     string       `json:"confirm,omitempty"`
	Multiple    bool         `json:"multiple,omitempty"`
	AllowOther  bool         `json:"allow_other,omitempty"`
	Items       []PromptItem `json:"items,omitempty"`
}

type PromptResult struct {
	Text      *string   `json:"text,omitempty"`
	IDs       *[]string `json:"ids,omitempty"`
	Cancelled bool      `json:"cancelled,omitempty"`
}

type configPrompter struct{}

// ? The clean prompt broker is callable from Go; the Lua fixture does not expose rex.ui.
func (s *Stream) Prompt(ctx context.Context, action string, prompt Prompt) (PromptResult, error) {
	return (configPrompter{}).Prompt(context.WithValue(ctx, requestingStreamKey{}, s), action, prompt)
}

func (configPrompter) Prompt(ctx context.Context, action string, prompt Prompt) (PromptResult, error) {
	stream, _ := ctx.Value(requestingStreamKey{}).(*Stream)
	if stream == nil || !stream.available() {
		return PromptResult{}, actionErrorf("client_unavailable", "a control connection is required")
	}
	ctx, cancel := context.WithTimeout(ctx, time.Minute)
	defer cancel()
	stop := context.AfterFunc(stream.ctx, cancel)
	defer stop()
	return askEveryApp(ctx, stream.server.clientStreams(), action, prompt)
}

func askEveryApp(ctx context.Context, streams []*Stream, action string, prompt Prompt) (PromptResult, error) {
	shared := &sharedPrompt{}
	var calls []*promptCall
	var failures promptFailures
	for _, stream := range streams {
		if stream.principal.Info.Kind != "app" || !stream.available() {
			continue
		}
		id, reply := stream.pending.addChecked(ctx, false, func(raw json.RawMessage) error {
			return checkPromptResult(prompt, raw)
		}, shared.admit)
		payload := map[string]any{"call_id": id, "action": action, "prompt": prompt}
		if deadline, ok := ctx.Deadline(); ok {
			payload["timeout_ms"] = max(0, time.Until(deadline).Milliseconds())
		}
		if err := stream.sendEventOnConn("client_prompt_requested", payload); err != nil {
			stream.removePending(id)
			failures.add(err)
			continue
		}
		calls = append(calls, &promptCall{stream, id, reply})
	}
	return shared.run(ctx, calls, failures)
}

type sharedPrompt struct {
	mu      sync.Mutex
	stopped bool
}

func (s *sharedPrompt) admit(answer bool) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.stopped {
		return false
	}
	if answer {
		s.stopped = true
	}
	return true
}

func (s *sharedPrompt) stop() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.stopped = true
}

func (s *sharedPrompt) run(ctx context.Context, calls []*promptCall, failures promptFailures) (PromptResult, error) {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	replies := make(chan promptCallResult, len(calls))
	for _, c := range calls {
		go func() { replies <- c.wait(ctx) }()
	}
	var winner *promptCall
	defer func() {
		s.stop()
		for _, c := range calls {
			c.stream.removePending(c.id)
			if c != winner {
				reason := "cancelled"
				if winner != nil {
					reason = "answered"
				}
				c.notifyEnded(reason)
			}
		}
	}()
	for range calls {
		select {
		case <-ctx.Done():
			return PromptResult{}, ctx.Err()
		case r := <-replies:
			if r.reply.err != nil {
				failures.add(r.reply.err)
				continue
			}
			winner = r.call
			return promptAnswer(r.reply.result)
		}
	}
	if failures.err != nil {
		return PromptResult{}, failures.err
	}
	return PromptResult{}, actionErrorf("client_unavailable", "no connected apps can show the prompt")
}

type promptCall struct {
	stream *Stream
	id     string
	reply  <-chan callReply
}

type promptCallResult struct {
	call  *promptCall
	reply callReply
}

func (c *promptCall) wait(ctx context.Context) promptCallResult {
	select {
	case reply := <-c.reply:
		return promptCallResult{c, reply}
	case <-ctx.Done():
		return promptCallResult{c, callReply{err: ctx.Err()}}
	case <-c.stream.ctx.Done():
		return promptCallResult{c, callReply{err: actionErrorf("client_unavailable", "client disconnected")}}
	}
}

func (c *promptCall) notifyEnded(reason string) {
	_ = c.stream.sendEventOnConn("client_prompt_ended", map[string]string{"call_id": c.id, "reason": reason})
}

type promptFailures struct{ err error }

func (f *promptFailures) add(err error) { f.err = errors.Join(f.err, err) }

func checkPromptResult(prompt Prompt, raw json.RawMessage) error {
	answer, err := promptAnswer(raw)
	if err != nil || answer.Cancelled {
		return err
	}
	if answer.Text != nil && (len(prompt.Items) == 0 || prompt.AllowOther) {
		return nil
	}
	if answer.IDs != nil && len(prompt.Items) != 0 && (prompt.Multiple || len(*answer.IDs) == 1) {
		seen := map[string]bool{}
		for _, id := range *answer.IDs {
			if seen[id] || !slices.ContainsFunc(prompt.Items, func(item PromptItem) bool { return item.ID == id }) {
				return actionErrorf("bad_request", "invalid prompt choice %q", id)
			}
			seen[id] = true
		}
		return nil
	}
	return actionErrorf("bad_request", "invalid prompt result")
}

func promptAnswer(raw json.RawMessage) (PromptResult, error) {
	var result PromptResult
	if err := decodeAPIObject(raw, &result); err != nil {
		return result, err
	}
	n := 0
	if result.Text != nil {
		n++
	}
	if result.IDs != nil {
		n++
	}
	if result.Cancelled {
		n++
	}
	if n != 1 {
		return result, actionErrorf("bad_request", "expected exactly one prompt answer")
	}
	return result, nil
}
