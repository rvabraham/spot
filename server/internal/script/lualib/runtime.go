package lualib

import (
	"context"
	"fmt"
	"slices"
	"sort"
	"strings"
	"sync"

	"github.com/rvabraham/spot/server/internal/programresume/trust"
	lua "github.com/yuin/gopher-lua"
)

type ActionHandler func(context.Context, string) (bool, error)

type Runtime struct {
	mu                sync.Mutex
	state             *lua.LState
	bindings          map[string]lua.LValue
	keys              []string
	action            ActionHandler
	resume            *trust.Policy
	plugins           []PluginDeclaration
	pluginDiagnostics []PluginDiagnostic
}

func New(action ActionHandler) *Runtime { return &Runtime{action: action} }

// ? Registers the global binding subset on upstream gopher-lua.
func (r *Runtime) Reload(ctx context.Context, source string) error {
	return r.ReloadScripts(ctx, []Script{{Source: source}})
}

type Script struct {
	Name, Source string
}

func (r *Runtime) ReloadScripts(ctx context.Context, scripts []Script) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	next := lua.NewState(lua.Options{SkipOpenLibs: true})
	lua.OpenBase(next)
	next.Pop(1)
	for _, name := range []string{"dofile", "loadfile", "load", "loadstring", "collectgarbage"} {
		next.SetGlobal(name, lua.LNil)
	}
	bindings := make(map[string]lua.LValue)
	r.resume = nil
	rules := make(map[string]trust.Rule)
	var plugins []PluginDeclaration
	var pluginDiagnostics []PluginDiagnostic
	pluginSources := make(map[string]string)
	loading := true
	spot := next.NewTable()
	next.SetFuncs(spot, map[string]lua.LGFunction{
		"bind": func(l *lua.LState) int {
			key := strings.TrimSpace(l.CheckString(1))
			value := l.Get(2)
			if key == "" || (value.Type() != lua.LTString && value.Type() != lua.LTFunction) {
				l.RaiseError("expected key and action or function")
				return 0
			}
			bindings[key] = value
			return 0
		},
		"unbind": func(l *lua.LState) int { delete(bindings, l.CheckString(1)); return 0 },
		"plugin": func(l *lua.LState) int {
			if !loading {
				l.RaiseError("plugins can only be declared while the file loads")
				return 0
			}
			p, err := parsePlugin(l.Get(1))
			p.Source = strings.TrimSuffix(strings.TrimSpace(l.Where(1)), ":")
			if err != nil {
				suffix := ", so this entry is ignored"
				if p.Name != "" {
					suffix += fmt.Sprintf(" and plugin %q is kept as it was", p.Name)
				}
				pluginDiagnostics = append(pluginDiagnostics, PluginDiagnostic{p.Name, p.Source, "rex.plugin: " + err.Error() + suffix})
			} else if first, exists := pluginSources[p.Name]; exists {
				message := fmt.Sprintf("rex.plugin: the entry at %s already uses the name %q, so this entry is ignored", first, p.Name)
				pluginDiagnostics = append(pluginDiagnostics, PluginDiagnostic{p.Name, p.Source, message})
			} else {
				pluginSources[p.Name] = p.Source
				plugins = append(plugins, p)
			}
			return 0
		},
		"set": func(l *lua.LState) int {
			key := l.CheckString(1)
			if key == "resume.defaults" && l.Get(2) == lua.LFalse {
				return 0
			}
			name, ok := strings.CutPrefix(key, "resume.trust.")
			if !ok || name == "" || strings.ContainsRune(name, '.') {
				l.RaiseError("unsupported setting %q", key)
				return 0
			}
			if l.Get(2) == lua.LFalse {
				delete(rules, name)
				return 0
			}
			table := l.CheckTable(2)
			rule := trust.Rule{Name: name}
			table.ForEach(func(key, value lua.LValue) {
				switch key {
				case lua.LString("command"):
					rule.Command = resumeStrings(l, value)
				case lua.LString("detect"):
					flag, ok := value.(lua.LBool)
					if !ok {
						l.RaiseError("resume rule detect must be a boolean")
					}
					rule.Detect = bool(flag)
				case lua.LString("dir"):
					if dir, ok := value.(lua.LString); ok {
						rule.Dirs = []string{string(dir)}
					} else if value != lua.LFalse {
						rule.Dirs = resumeStrings(l, value)
					}
				default:
					l.RaiseError("unsupported resume rule field %q", key.String())
				}
			})
			rules[name] = rule
			return 0
		},
	})
	next.SetGlobal("spot", spot)
	next.SetGlobal("rex", spot)
	next.SetContext(ctx)
	for _, script := range scripts {
		fn, err := next.Load(strings.NewReader(script.Source), script.Name)
		if err == nil {
			next.Push(fn)
			err = next.PCall(0, 0, nil)
		}
		if err != nil {
			next.Close()
			return err
		}
	}
	config := make([]trust.Rule, 0, len(rules))
	for _, rule := range rules {
		config = append(config, rule)
	}
	policy, err := trust.Compile(config)
	if err != nil {
		next.Close()
		return err
	}
	next.RemoveContext()
	loading = false
	if r.state != nil {
		r.state.Close()
	}
	r.state, r.bindings = next, bindings
	r.resume = policy
	r.plugins, r.pluginDiagnostics = plugins, pluginDiagnostics
	r.keys = nil
	for key, value := range bindings {
		if value.Type() == lua.LTFunction {
			r.keys = append(r.keys, key)
		}
	}
	sort.Strings(r.keys)
	return nil
}

func (r *Runtime) Plugins() ([]PluginDeclaration, []PluginDiagnostic) {
	r.mu.Lock()
	defer r.mu.Unlock()
	plugins := slices.Clone(r.plugins)
	for i := range plugins {
		p := &plugins[i]
		p.Command, p.Env, p.Settings = slices.Clone(p.Command), slices.Clone(p.Env), slices.Clone(p.Settings)
	}
	return plugins, slices.Clone(r.pluginDiagnostics)
}

func resumeStrings(l *lua.LState, value lua.LValue) []string {
	table, ok := value.(*lua.LTable)
	if !ok {
		l.RaiseError("expected a list of strings in resume rule")
		return nil
	}
	values := make([]string, 0, table.Len())
	table.ForEach(func(key, item lua.LValue) {
		str, ok := item.(lua.LString)
		if !ok || key != lua.LNumber(len(values)+1) {
			l.RaiseError("expected a list of strings in resume rule")
			return
		}
		values = append(values, string(str))
	})
	return values
}

func (r *Runtime) ResumePolicy() *trust.Policy {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.resume
}

func (r *Runtime) DisableResume() {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.resume = nil
}

func (r *Runtime) FunctionKeys() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]string{}, r.keys...)
}

func (r *Runtime) ActionBindings() map[string]string {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := make(map[string]string)
	for key, value := range r.bindings {
		if action, ok := value.(lua.LString); ok {
			out[key] = string(action)
		}
	}
	return out
}

func (r *Runtime) BindingCount() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return len(r.bindings)
}

func (r *Runtime) DispatchFunction(ctx context.Context, key string) (bool, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if _, found := slices.BinarySearch(r.keys, key); !found {
		return false, nil
	}
	fn, ok := r.bindings[key].(*lua.LFunction)
	if !ok {
		return false, nil
	}
	return r.callFunction(ctx, key, fn)
}

func (r *Runtime) Dispatch(ctx context.Context, key string) (bool, error) {
	r.mu.Lock()
	value := r.bindings[key]
	switch val := value.(type) {
	case lua.LString:
		r.mu.Unlock()
		if r.action == nil {
			return false, fmt.Errorf("no handler for %s", val)
		}
		return r.action(ctx, string(val))
	case *lua.LFunction:
		defer r.mu.Unlock()
		return r.callFunction(ctx, key, val)
	default:
		r.mu.Unlock()
		return false, nil
	}
}

func (r *Runtime) callFunction(ctx context.Context, key string, fn *lua.LFunction) (bool, error) {
	state := r.state
	state.SetContext(ctx)
	defer state.RemoveContext()
	event := state.NewTable()
	event.RawSetString("key", lua.LString(key))
	if err := state.CallByParam(lua.P{Fn: fn, NRet: 1, Protect: true}, lua.LNil, event); err != nil {
		return false, err
	}
	handled := lua.LVAsBool(state.Get(-1))
	state.Pop(1)
	return handled, nil
}

func (r *Runtime) Close() {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.resume = nil
	r.plugins, r.pluginDiagnostics = nil, nil
	if r.state != nil {
		r.state.Close()
		r.state = nil
		r.bindings = nil
		r.keys = nil
	}
}
