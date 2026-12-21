package cli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"time"

	control "github.com/rvabraham/spot/server/internal/server/http"
	"github.com/spf13/cobra"
)

func (t *endpoint) newWaitCommand() *cobra.Command {
	var scope scopeOptions
	var limit time.Duration
	var asJSON bool
	cmd := &cobra.Command{Use: "wait TARGET", Args: cobra.ExactArgs(1), RunE: func(cmd *cobra.Command, args []string) error {
		if limit < 0 {
			return errors.New("--for must not be negative")
		}
		ctx, cancel := newWaitContext(cmd.Context(), limit)
		defer cancel()
		payload, code, err := t.runWait(ctx, args[0], scope)
		if err != nil {
			if ctx.Err() != nil {
				err = classifyWaitStreamError(ctx, err, limit)
				if limit > 0 && errors.Is(ctx.Err(), context.DeadlineExceeded) {
					cmd.PrintErrf("Error: %v\n", err)
				}
			}
			return err
		}
		if asJSON {
			if err := writeWaitJSON(cmd.OutOrStdout(), payload); err != nil {
				return err
			}
		}
		return waitExitError(code)
	}}
	blockScopeFlags(cmd, &scope)
	cmd.Flags().DurationVar(&limit, "for", 0, "give up after DURATION")
	cmd.Flags().BoolVar(&asJSON, "json", false, "write terminating payload")
	return cmd
}

func (t *endpoint) runWait(ctx context.Context, query string, scope scopeOptions) (json.RawMessage, int, error) {
	if err := checkTarget(query); err != nil {
		return nil, 0, err
	}
	open, cancel := context.WithTimeout(ctx, t.timeout)
	client, err := t.openControl(open)
	cancel()
	if err != nil {
		return nil, 0, err
	}
	defer client.Close()
	call := t.waitCall(ctx, client)
	if err := call("session.attach_all", map[string]string{"event_scope": "all"}, nil); err != nil {
		return nil, 0, err
	}
	var target targetCandidate
	switch {
	case scope.window != "":
		target, err = t.resolveTarget(call, scope, "block", query)
	case scope.session != "":
		target, err = t.resolveAnyTarget(call, scope, query, []string{"block", "window"})
	default:
		target, err = t.resolveAnyTarget(call, scope, query, []string{"block", "window", "session"})
	}
	if err != nil {
		return nil, 0, err
	}
	switch target.Kind {
	case "session":
		return t.waitForSession(ctx, client, target)
	case "window":
		return t.waitForWindow(ctx, client, target)
	default:
		return t.waitForBlock(ctx, client, call, target)
	}
}

func (t *endpoint) waitCall(ctx context.Context, client *control.ControlClient) targetCall {
	return func(method string, input any, out any) error {
		request, cancel := context.WithTimeout(ctx, t.timeout)
		defer cancel()
		raw, err := json.Marshal(input)
		if err != nil {
			return err
		}
		raw, err = client.Call(request, method, raw)
		if err != nil || out == nil {
			return err
		}
		return json.Unmarshal(raw, out)
	}
}

func (t *endpoint) waitForSession(ctx context.Context, client *control.ControlClient, target targetCandidate) (json.RawMessage, int, error) {
	return waitForBlockEnd(ctx, client, target, false)
}

func (t *endpoint) waitForWindow(ctx context.Context, client *control.ControlClient, target targetCandidate) (json.RawMessage, int, error) {
	return waitForBlockEnd(ctx, client, target, false)
}

func (t *endpoint) waitForBlock(ctx context.Context, client *control.ControlClient, call targetCall, target targetCandidate) (json.RawMessage, int, error) {
	var blocks struct{ Blocks []placementBlock }
	if err := call("session.list_blocks", map[string]string{"session_id": target.Session}, &blocks); err != nil {
		if err.Error() == "session_not_found" {
			return missingBlockResult(target.Block)
		}
		return nil, 0, err
	}
	creator, found := blockCreatorInView(blocks.Blocks, target.Block)
	if !found {
		return missingBlockResult(target.Block)
	}
	if creator == "com.superlogical.terminal" {
		return waitForTerminalBlock(ctx, client, call, target)
	}
	return waitForBlockEnd(ctx, client, target, false)
}

func blockCreatorInView(blocks []placementBlock, id string) (string, bool) {
	for _, block := range blocks {
		if block.ID == id {
			return block.Creator, true
		}
	}
	return "", false
}

func waitForTerminalBlock(ctx context.Context, client *control.ControlClient, call targetCall, target targetCandidate) (json.RawMessage, int, error) {
	payload, err := terminalLastExit(call, target)
	if err == nil && len(payload) > 0 {
		return waitResultForChildExit(payload)
	}
	if err != nil && err.Error() != "session_not_found" && err.Error() != "block not found" {
		return nil, 0, err
	}
	return waitForBlockEnd(ctx, client, target, true)
}

func missingBlockResult(id string) (json.RawMessage, int, error) {
	payload, err := json.Marshal(map[string]string{"block_id": id})
	return payload, 1, err
}

func terminalLastExit(call func(string, any, any) error, target targetCandidate) (json.RawMessage, error) {
	var process struct {
		LastExit json.RawMessage `json:"last_exit"`
	}
	if err := call("com.superlogical.terminal.process", map[string]string{"session_id": target.Session, "block_id": target.Block}, &process); err != nil {
		return nil, err
	}
	if string(process.LastExit) == "null" {
		return nil, nil
	}
	return process.LastExit, nil
}

func waitForBlockEnd(ctx context.Context, client *control.ControlClient, target targetCandidate, terminal bool) (json.RawMessage, int, error) {
	handle := newBlockEndHandler(target, terminal)
	for {
		msg, err := client.ReadEvent(ctx)
		if err != nil {
			if ctx.Err() != nil {
				return nil, 0, ctx.Err()
			}
			return nil, 0, classifyWaitStreamError(ctx, err, 0)
		}
		var event struct {
			Session string `json:"session_id"`
			Event   struct {
				Type    string
				Payload json.RawMessage
			}
		}
		if err := json.Unmarshal(msg.Payload, &event); err != nil || event.Session != target.Session {
			continue
		}
		if msg.Method == "session_destroyed" {
			if terminal {
				return msg.Payload, 1, nil
			}
			return waitResultForDestroyedSession(msg.Payload)
		}
		if msg.Method != "session_event" {
			continue
		}
		if result, status, err := handle(event.Event.Type, event.Event.Payload); result != nil || err != nil {
			return result, status, err
		}
	}
}

// ? Fixture messages carry JSON payloads instead of the native typed events.
func newBlockEndHandler(target targetCandidate, terminal bool) func(string, json.RawMessage) (json.RawMessage, int, error) {
	return func(kind string, payload json.RawMessage) (json.RawMessage, int, error) {
		var item struct {
			Block   string          `json:"block_id"`
			Window  string          `json:"window_id"`
			Creator string          `json:"creator_name"`
			Name    string          `json:"name"`
			Payload json.RawMessage `json:"payload"`
			Event   struct {
				Type    string
				Payload json.RawMessage
			}
		}
		if err := json.Unmarshal(payload, &item); err != nil {
			return nil, 0, nil
		}
		switch kind {
		case "window_closed":
			if target.Kind == "window" && item.Window == target.Window {
				return waitResultForClosedWindow(payload)
			}
		case "block_closed":
			if target.Kind == "block" && item.Block == target.Block {
				return waitResultForClosedBlock(payload, terminal)
			}
		case "block_event":
			if terminal && item.Block == target.Block && item.Creator == "com.superlogical.terminal" {
				if item.Name == "child_exited" {
					return waitResultForChildExit(item.Payload)
				}
				if item.Event.Type == "child_exited" {
					return waitResultForChildExit(item.Event.Payload)
				}
			}
		}
		return nil, 0, nil
	}
}

// ? Fixture payloads already contain the result fields.
func waitResultForClosedBlock(payload json.RawMessage, terminal bool) (json.RawMessage, int, error) {
	if terminal {
		return payload, 1, nil
	}
	return payload, 0, nil
}

func waitResultForClosedWindow(payload json.RawMessage) (json.RawMessage, int, error) {
	return payload, 0, nil
}

func waitResultForDestroyedSession(payload json.RawMessage) (json.RawMessage, int, error) {
	return payload, 0, nil
}

func newWaitContext(parent context.Context, limit time.Duration) (context.Context, context.CancelFunc) {
	if limit <= 0 {
		return context.WithCancel(parent)
	}
	return context.WithTimeout(parent, limit)
}

func classifyWaitStreamError(ctx context.Context, err error, limit time.Duration) error {
	if limit > 0 && errors.Is(ctx.Err(), context.DeadlineExceeded) {
		return withExitStatus(1, fmt.Errorf("wait timed out after %s: %w", limit, context.DeadlineExceeded))
	}
	return classifyEventStreamError(err)
}

func waitResultForChildExit(payload json.RawMessage) (json.RawMessage, int, error) {
	var exit struct {
		Code *int `json:"exit_code"`
	}
	if json.Unmarshal(payload, &exit) != nil || exit.Code == nil || *exit.Code < 0 {
		return payload, 1, nil
	}
	return payload, *exit.Code % 256, nil
}

func waitExitError(code int) error {
	if code == 0 {
		return nil
	}
	return &quietExitError{status: code}
}

func writeWaitJSON(out io.Writer, payload json.RawMessage) error {
	return json.NewEncoder(out).Encode(payload)
}
