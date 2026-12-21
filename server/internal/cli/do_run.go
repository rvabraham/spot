package cli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"maps"
	"math"
	"strings"
	"sync"

	"github.com/spf13/cobra"
	lua "github.com/yuin/gopher-lua"
)

func (t *endpoint) runLuaScript(cmd *cobra.Command, run actionRun, name, source string, raw json.RawMessage) error {
	if t.client != "" {
		return errors.New("fixture scripts do not support explicit client targets")
	}
	target, err := run.luaTarget(t, cmd)
	if err != nil {
		return err
	}
	return run.runLua(cmd, t, name, source, raw, target)
}

func (run actionRun) runLua(cmd *cobra.Command, t *endpoint, name, source string, raw json.RawMessage, target targetCandidate) error {
	state := lua.NewState(lua.Options{SkipOpenLibs: true})
	defer state.Close()
	state.SetContext(cmd.Context())
	for _, open := range []lua.LGFunction{lua.OpenBase, lua.OpenTable, lua.OpenString, lua.OpenMath} {
		open(state)
		state.Pop(1)
	}
	for _, global := range []string{"dofile", "loadfile"} {
		state.SetGlobal(global, lua.LNil)
	}
	args := map[string]any{}
	if len(raw) != 0 {
		if err := json.Unmarshal(raw, &args); err != nil {
			return err
		}
	}
	spot := state.NewTable()
	spot.RawSetString("args", scriptValueToLua(state, args))
	runtime := newScriptRuntime(cmd, state, t, target, run)
	defer runtime.close()
	runtime.register(spot)
	spot.RawSetString("log", state.NewFunction(func(l *lua.LState) int {
		handler := scriptLogHandler{w: cmd.ErrOrStderr(), level: slog.LevelInfo}
		logger := slog.New(&handler)
		logger.InfoContext(l.Context(), l.CheckString(1))
		return 0
	}))
	invoker := luaActionInvoker{endpoint: t, target: target}
	spot.RawSetString("call", state.NewFunction(func(l *lua.LState) int {
		method := l.CheckString(1)
		var payload json.RawMessage
		if value := l.Get(2); value != lua.LNil {
			object, err := scriptValueFromLua(value, 0)
			if err == nil {
				payload, err = json.Marshal(object)
			}
			if err != nil {
				l.RaiseError("%s", err)
				return 0
			}
			if _, err := apiArgs(payload); err != nil {
				l.RaiseError("%s", err)
				return 0
			}
		}
		result, err := invoker.InvokeRaw(l.Context(), method, payload)
		var decoded any
		if err == nil && len(result) != 0 {
			err = json.Unmarshal(result, &decoded)
		}
		if err != nil {
			l.RaiseError("%s", err)
			return 0
		}
		l.Push(scriptValueToLua(state, decoded))
		return 1
	}))
	state.SetGlobal("spot", spot)
	state.SetGlobal("rex", spot)
	return t.runScriptAction(cmd, run, name, source, state, runtime)
}

func (t *endpoint) runScriptAction(cmd *cobra.Command, run actionRun, name, source string, state *lua.LState, runtime *scriptRuntime) error {
	fn, err := state.Load(strings.NewReader(source), name)
	if err != nil {
		return t.scriptError(err)
	}
	state.Push(fn)
	if err := state.PCall(0, 1, nil); err != nil {
		return t.scriptError(runEndError(cmd.Context(), err))
	}
	value := state.Get(-1)
	if run.action != "" {
		value, err = runtime.callAction(name, run.action)
		if err != nil {
			return err
		}
	}
	if err := printScriptValue(cmd, value, run.asJSON); err != nil {
		return err
	}
	return runtime.listen()
}

func printScriptValue(cmd *cobra.Command, value lua.LValue, asJSON bool) error {
	if value == lua.LNil {
		return nil
	}
	if str, ok := value.(lua.LString); ok && !asJSON {
		_, err := fmt.Fprintln(cmd.OutOrStdout(), string(str))
		return err
	}
	converted, err := scriptValueFromLua(value, 0)
	if err != nil {
		return err
	}
	return json.NewEncoder(cmd.OutOrStdout()).Encode(converted)
}

type luaActionInvoker struct {
	endpoint *endpoint
	target   targetCandidate
}

func (l *luaActionInvoker) InvokeRaw(ctx context.Context, method string, payload json.RawMessage) (json.RawMessage, error) {
	if l.target.Session != "" {
		var err error
		payload, err = addSessionIDToAPIArgs(payload, l.target.Session)
		if err != nil {
			return nil, err
		}
	}
	if l.target.Block != "" {
		fields, err := apiArgs(payload)
		if err != nil {
			return nil, err
		}
		if _, exists := fields["block_id"]; !exists {
			fields["block_id"], _ = json.Marshal(l.target.Block)
			payload, err = json.Marshal(fields)
			if err != nil {
				return nil, err
			}
		}
	}
	return (requestInvoker{endpoint: l.endpoint, session: l.target.Session}).InvokeRaw(ctx, method, payload)
}

func runEndError(ctx context.Context, err error) error {
	if ctx.Err() != nil {
		return ctx.Err()
	}
	return err
}

func (t *endpoint) scriptError(err error) error {
	return withExitStatus(scriptExitStatus(err), err)
}

func scriptExitStatus(err error) int {
	var status exitStatuser
	if errors.As(err, &status) {
		return status.ExitStatus()
	}
	return ExitStatus(err)
}

type targetedClient struct {
	t        *endpoint
	cmd      *cobra.Command
	selector string
	client   *listedClient
}

func (c *targetedClient) ID() string {
	if c.client != nil {
		return c.client.ID
	}
	return ""
}

func (c *targetedClient) resolve() error {
	if c.client != nil {
		return nil
	}
	client, err := c.t.resolveClient(c.cmd, c.selector)
	if err == nil {
		c.client = &client
	}
	return err
}

func (c *targetedClient) Perform(action map[string]any) (json.RawMessage, error) {
	if err := c.resolve(); err != nil {
		return nil, err
	}
	params := maps.Clone(action)
	if params == nil {
		params = make(map[string]any)
	}
	params["client_id"] = c.ID()
	payload, err := json.Marshal(params)
	if err != nil {
		return nil, err
	}
	return c.t.clientPerform(c.cmd, payload)
}

type scriptLogHandler struct {
	mu    sync.Mutex
	w     io.Writer
	level slog.Level
}

func (h *scriptLogHandler) Enabled(_ context.Context, level slog.Level) bool { return h.level <= level }

func (h *scriptLogHandler) Handle(_ context.Context, r slog.Record) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	_, err := fmt.Fprintf(h.w, "%s: %s\n", r.Level, r.Message)
	return err
}

func (h *scriptLogHandler) WithAttrs(_ []slog.Attr) slog.Handler { return h }
func (h *scriptLogHandler) WithGroup(_ string) slog.Handler      { return h }

func scriptValueToLua(state *lua.LState, value any) lua.LValue {
	switch value := value.(type) {
	case bool:
		return lua.LBool(value)
	case float64:
		return lua.LNumber(value)
	case string:
		return lua.LString(value)
	case []any:
		table := state.NewTable()
		for i, item := range value {
			table.RawSetInt(i+1, scriptValueToLua(state, item))
		}
		return table
	case map[string]any:
		table := state.NewTable()
		for key, item := range value {
			table.RawSetString(key, scriptValueToLua(state, item))
		}
		return table
	default:
		return lua.LNil
	}
}

func scriptValueFromLua(value lua.LValue, depth int) (any, error) {
	if depth > 100 {
		return nil, errors.New("Lua result is nested too deeply or cyclic")
	}
	switch value := value.(type) {
	case *lua.LNilType:
		return nil, nil
	case lua.LBool:
		return bool(value), nil
	case lua.LString:
		return string(value), nil
	case lua.LNumber:
		return float64(value), nil
	case *lua.LTable:
		fields := map[string]any{}
		elements := map[int]any{}
		var err error
		value.ForEach(func(key, item lua.LValue) {
			if err != nil {
				return
			}
			var converted any
			converted, err = scriptValueFromLua(item, depth+1)
			if err != nil {
				return
			}
			switch key := key.(type) {
			case lua.LString:
				fields[string(key)] = converted
			case lua.LNumber:
				n := float64(key)
				if n < 1 || n > math.MaxInt32 || n != math.Trunc(n) {
					err = errors.New("Lua array indices must be positive integers")
					return
				}
				elements[int(n)] = converted
			default:
				err = errors.New("Lua table keys must be strings or array indices")
			}
		})
		if err != nil {
			return nil, err
		}
		if len(elements) == 0 {
			return fields, nil
		}
		if len(fields) != 0 {
			return nil, errors.New("cannot encode a Lua table with both fields and array indices")
		}
		array := make([]any, len(elements))
		for i := range array {
			var ok bool
			array[i], ok = elements[i+1]
			if !ok {
				return nil, errors.New("cannot encode a sparse Lua array")
			}
		}
		return array, nil
	default:
		return nil, fmt.Errorf("cannot encode Lua %s", value.Type())
	}
}
