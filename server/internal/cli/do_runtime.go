package cli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"math"
	"slices"
	"time"

	"github.com/spf13/cobra"
	lua "github.com/yuin/gopher-lua"
)

type scriptOptions struct {
	action                string
	listenFor             time.Duration
	allSessions, failFast bool
}

type scriptRuntime struct {
	cmd      *cobra.Command
	state    *lua.LState
	endpoint *endpoint
	target   targetCandidate
	run      actionRun
	actions  map[string]*lua.LFunction
	handlers map[string][]*lua.LFunction
	stream   scriptEventStream
	stop     *int
	timers   []*scriptTimer
}

type scriptTimer struct {
	fn       *lua.LFunction
	deadline time.Time
	interval time.Duration
	active   bool
}

func newScriptRuntime(cmd *cobra.Command, state *lua.LState, endpoint *endpoint, target targetCandidate, run actionRun) *scriptRuntime {
	return &scriptRuntime{cmd: cmd, state: state, endpoint: endpoint, target: target, run: run,
		actions: make(map[string]*lua.LFunction), handlers: make(map[string][]*lua.LFunction)}
}

func (r *scriptRuntime) register(spot *lua.LTable) {
	spot.RawSetString("after", r.timerFunction(false))
	spot.RawSetString("every", r.timerFunction(true))
	for _, field := range []struct{ name, value string }{{"session_id", r.target.Session}, {"block_id", r.target.Block}} {
		if field.value != "" {
			spot.RawSetString(field.name, lua.LString(field.value))
		}
	}
	spot.RawSetString("action", r.state.NewFunction(func(l *lua.LState) int {
		spec := l.CheckTable(1)
		name, ok := spec.RawGetString("name").(lua.LString)
		fn, callable := spec.RawGetString("run").(*lua.LFunction)
		if !ok || name == "" || !callable {
			l.ArgError(1, "action needs a name and a run function")
			return 0
		}
		r.actions[string(name)] = fn
		return 0
	}))
	spot.RawSetString("on", r.state.NewFunction(func(l *lua.LState) int {
		event, handler := l.CheckString(1), l.CheckFunction(2)
		if err := r.attach(); err != nil {
			l.RaiseError("%s", err)
			return 0
		}
		r.handlers[event] = append(r.handlers[event], handler)
		return 0
	}))
	spot.RawSetString("stop", r.state.NewFunction(func(l *lua.LState) int {
		code := l.OptInt(1, 0)
		if code < 0 || code > 255 {
			l.ArgError(1, "exit status must be between 0 and 255")
			return 0
		}
		r.stop = &code
		return 0
	}))
}

func (r *scriptRuntime) timerFunction(repeat bool) *lua.LFunction {
	name := "rex.after"
	if repeat {
		name = "rex.every"
	}
	return r.state.NewFunction(func(l *lua.LState) int {
		value := l.Get(1)
		number, ok := value.(lua.LNumber)
		if !ok {
			l.RaiseError("%s: seconds must be a number, got %s", name, value.Type())
			return 0
		}
		seconds := float64(number)
		if seconds < 0 || repeat && seconds == 0 || math.IsNaN(seconds) || seconds >= float64(math.MaxInt64)/float64(time.Second) {
			l.ArgError(1, "invalid timer interval")
			return 0
		}
		fn := l.CheckFunction(2)
		r.pruneTimers()
		if len(r.timers) >= 1024 {
			code := 1
			r.stop = &code
			l.RaiseError("too many active timers")
			return 0
		}
		delay := time.Duration(seconds * float64(time.Second))
		timer := &scriptTimer{fn: fn, deadline: time.Now().Add(delay), active: true}
		if repeat {
			timer.interval = max(delay, time.Nanosecond)
		}
		r.timers = append(r.timers, timer)
		handle := l.NewTable()
		handle.RawSetString("active", l.NewFunction(func(l *lua.LState) int {
			l.Push(lua.LBool(timer.active))
			return 1
		}))
		handle.RawSetString("cancel", l.NewFunction(func(*lua.LState) int {
			timer.active = false
			return 0
		}))
		l.Push(handle)
		return 1
	})
}

func (r *scriptRuntime) pruneTimers() {
	r.timers = slices.DeleteFunc(r.timers, func(timer *scriptTimer) bool { return !timer.active })
}

func (r *scriptRuntime) nextTimer() *scriptTimer {
	r.pruneTimers()
	var next *scriptTimer
	for _, timer := range r.timers {
		if next == nil || timer.deadline.Before(next.deadline) {
			next = timer
		}
	}
	return next
}

func (r *scriptRuntime) fireTimer(timer *scriptTimer) {
	if timer.interval == 0 {
		timer.active = false
	}
	ctx := r.luaContext(r.target.Session)
	ctx.RawSetString("origin", lua.LString("timer"))
	if err := r.state.CallByParam(lua.P{Fn: timer.fn, NRet: 0, Protect: true}, ctx); err != nil {
		r.cmd.PrintErrf("Error: %s\n", err)
	}
	if timer.active {
		timer.deadline = time.Now().Add(timer.interval)
	}
}

func (r *scriptRuntime) attach() error {
	if r.stream.eventStream != nil {
		return nil
	}
	ctx, cancel := context.WithTimeout(r.cmd.Context(), r.endpoint.timeout)
	defer cancel()
	client, err := r.endpoint.connect(ctx)
	if err != nil {
		return err
	}
	r.stream = scriptEventStream{&eventStream{client: client, all: r.run.allSessions}}
	if r.target.Session != "" && !r.run.allSessions {
		err = r.stream.Attach(ctx, r.target.Session)
	} else {
		scope := "session"
		if r.run.allSessions {
			scope = "all"
		}
		raw, _ := json.Marshal(map[string]string{"event_scope": scope})
		_, err = client.Call(ctx, "session.attach_all", raw)
	}
	if err != nil {
		r.close()
		r.stream = scriptEventStream{}
	}
	return err
}

func (r *scriptRuntime) close() {
	if r.stream.eventStream != nil {
		_ = r.stream.client.Close()
	}
}

func (r *scriptRuntime) luaContext(session string) *lua.LTable {
	ctx := r.state.NewTable()
	ctx.RawSetString("origin", lua.LString(r.run.origin))
	if session != "" {
		ctx.RawSetString("session_id", lua.LString(session))
	}
	if r.target.Block != "" {
		ctx.RawSetString("block_id", lua.LString(r.target.Block))
	}
	return ctx
}

func (r *scriptRuntime) callAction(path, action string) (lua.LValue, error) {
	handler := r.actions[action]
	if handler == nil {
		known := slices.Sorted(maps.Keys(r.actions))
		if len(known) == 0 {
			return nil, fmt.Errorf("%s defines no action named %q. It defines no actions", path, action)
		}
		return nil, fmt.Errorf("%s defines no action named %q. Available actions: %v", path, action, known)
	}
	args := r.state.GetGlobal("rex").(*lua.LTable).RawGetString("args")
	if err := r.state.CallByParam(lua.P{Fn: handler, NRet: 1, Protect: true}, r.luaContext(r.target.Session), args); err != nil {
		return nil, err
	}
	value := r.state.Get(-1)
	r.state.Pop(1)
	return value, nil
}

func (r *scriptRuntime) listen() error {
	if r.stop != nil {
		return r.stopResult()
	}
	r.pruneTimers()
	if len(r.handlers) == 0 && len(r.timers) == 0 {
		return nil
	}
	count := 0
	for _, handlers := range r.handlers {
		count += len(handlers)
	}
	label, scope := "handler", "default session"
	if count != 1 {
		label = "handlers"
	}
	if r.target.Session != "" {
		scope = r.target.Session
	}
	if r.run.allSessions {
		scope = "every session"
	}
	if count != 0 {
		r.cmd.PrintErrf("listening: %d %s, %s; Ctrl-C to stop\n", count, label, scope)
	}
	if count := len(r.timers); count != 0 {
		label := "timers"
		if count == 1 {
			label = "timer"
		}
		r.cmd.PrintErrf("running: %d %s; Ctrl-C to stop\n", count, label)
	}
	ctx, cancel := context.WithCancel(r.cmd.Context())
	defer cancel()
	if r.run.listenFor != 0 {
		var endListen context.CancelFunc
		ctx, endListen = context.WithTimeout(ctx, r.run.listenFor)
		defer endListen()
	}
	r.state.SetContext(ctx)
	type readResult struct {
		event streamEvent
		err   error
	}
	var events <-chan readResult
	for r.stop == nil {
		if ctx.Err() != nil {
			if errors.Is(ctx.Err(), context.DeadlineExceeded) {
				return nil
			}
			return ctx.Err()
		}
		if events == nil && len(r.handlers) != 0 {
			results := make(chan readResult)
			stream := r.stream
			go func() {
				for {
					event, err := stream.Next(ctx)
					select {
					case results <- readResult{event, err}:
					case <-ctx.Done():
						return
					}
					if err != nil {
						return
					}
				}
			}()
			events = results
		}
		next := r.nextTimer()
		if next == nil && events == nil {
			return nil
		}
		var clock *time.Timer
		var tick <-chan time.Time
		if next != nil {
			clock = time.NewTimer(time.Until(next.deadline))
			tick = clock.C
		}
		var read readResult
		select {
		case <-tick:
			r.fireTimer(next)
			continue
		case read = <-events:
		case <-ctx.Done():
		}
		if clock != nil {
			clock.Stop()
		}
		event, err := read.event, read.err
		if errors.Is(ctx.Err(), context.DeadlineExceeded) || errors.Is(err, io.EOF) {
			return nil
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if err != nil {
			return err
		}
		var session string
		if event.Type == "session_event" {
			var envelope struct {
				Session string      `json:"session_id"`
				Event   streamEvent `json:"event"`
			}
			if err := json.Unmarshal(event.Payload, &envelope); err != nil {
				return err
			}
			session, event = envelope.Session, envelope.Event
		}
		handlers := r.handlers[event.Type]
		if len(handlers) == 0 {
			continue
		}
		var payload any
		if err := json.Unmarshal(event.Payload, &payload); err != nil {
			return err
		}
		for _, handler := range handlers {
			err := r.state.CallByParam(lua.P{Fn: handler, NRet: 0, Protect: true}, r.luaContext(session), scriptValueToLua(r.state, payload))
			if err != nil {
				r.cmd.PrintErrf("Error: %s\n", err)
				if r.run.failFast {
					return withExitStatus(1, err)
				}
			}
			if r.stop != nil {
				break
			}
		}
	}
	return r.stopResult()
}

func (r *scriptRuntime) stopResult() error {
	if r.stop != nil && *r.stop != 0 {
		return &quietExitError{status: *r.stop}
	}
	return nil
}
