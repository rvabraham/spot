package lualib

import (
	"context"
	"math"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	lua "github.com/yuin/gopher-lua"
)

func TestPluginDeclarations(t *testing.T) {
	r := New(nil)
	defer r.Close()
	program := "/usr/bin/true"
	if runtime.GOOS == "windows" {
		program = "C:/Windows/System32/cmd.exe"
	}
	source := strings.ReplaceAll(`rex.plugin({name = "dev.counter", command = {"PROGRAM", "arg"},
  env = {B = "two", A = "one"}, settings = {nested = {true, "two"}}})
rex.plugin({name = "dev.counter", command = {"PROGRAM"}})
rex.plugin({name = "dev.relative", command = {"true"}})
rex.plugin({name = "dev.disabled", command = {"PROGRAM"}, enabled = false})
rex.plugin({name = "../escape", command = {"PROGRAM"}})
rex.plugin({name = "dev.future", command = {"PROGRAM"}, future = true})
`, "PROGRAM", program)
	if err := r.ReloadScripts(context.Background(), []Script{{Name: "init.lua", Source: source}}); err != nil {
		t.Fatal(err)
	}
	plugins, diagnostics := r.Plugins()
	if len(plugins) != 2 || len(diagnostics) != 4 {
		t.Fatalf("plugins=%+v diagnostics=%+v", plugins, diagnostics)
	}
	p := plugins[0]
	if p.Name != "dev.counter" || !p.Enabled || p.Source != "init.lua:1" ||
		len(p.Command) != 2 || !filepath.IsAbs(p.Command[0]) || p.Command[1] != "arg" ||
		strings.Join(p.Env, ",") != "A=one,B=two" || string(p.Settings) != `{"nested":[true,"two"]}` ||
		plugins[1].Enabled || plugins[1].Name != "dev.disabled" {
		t.Fatalf("plugins=%+v, settings=%s", plugins, p.Settings)
	}
	for i, fragment := range []string{"already uses the name", "absolute path", "must use only lowercase letters", "unknown member"} {
		if !strings.Contains(diagnostics[i].Message, fragment) {
			t.Fatalf("diagnostic %d: %+v", i, diagnostics[i])
		}
	}
	p.Command[0], p.Env[0], p.Settings[0] = "", "", '!'
	if err := r.Reload(context.Background(), "invalid syntax"); err == nil {
		t.Fatal("invalid reload succeeded")
	}
	plugins, _ = r.Plugins()
	if len(plugins) != 2 || plugins[0].Command[0] != program || plugins[0].Env[0] != "A=one" || plugins[0].Settings[0] != '{' {
		t.Fatalf("failed reload or caller changed the declarations: %+v", plugins)
	}
}

func TestLuaDurationAndOptionalValue(t *testing.T) {
	state := lua.NewState()
	defer state.Close()
	state.SetGlobal("seconds", state.NewFunction(func(s *lua.LState) int {
		s.Push(lua.LNumber(CheckSeconds(s, "test", "seconds", OptValue(s, 1))))
		return 1
	}))
	if err := state.DoString(`assert(seconds(0.25) == 250000000)`); err != nil {
		t.Fatal(err)
	}
	for _, source := range []string{`seconds("1")`, `seconds(-1)`, `seconds()`} {
		if err := state.DoString(source); err == nil {
			t.Fatalf("accepted %s", source)
		}
	}
	if got := CheckSeconds(state, "test", "seconds", lua.LNumber(math.Inf(1))); got != math.MaxInt64 {
		t.Fatal(got)
	}
}

func TestReloadDispatchAndRollback(t *testing.T) {
	r := New(func(_ context.Context, action string) (bool, error) { return action == "new", nil })
	defer r.Close()
	ctx := context.Background()
	if err := r.Reload(ctx, `rex.bind("a", "new"); rex.bind("b", function(ctx, ev) return ev.key == "b" end)`); err != nil {
		t.Fatal(err)
	}
	short, cancel := context.WithTimeout(ctx, 20*time.Millisecond)
	defer cancel()
	if err := r.Reload(short, `while true do end`); err == nil {
		t.Fatal("uncancelled loop")
	}
	for _, key := range []string{"a", "b"} {
		if ok, err := r.Dispatch(ctx, key); !ok || err != nil {
			t.Fatalf("%s: %v %v", key, ok, err)
		}
	}
	if err := r.Reload(ctx, `rex.bind("a","new"); rex.unbind("a")`); err != nil {
		t.Fatal(err)
	}
	if ok, err := r.Dispatch(ctx, "a"); ok || err != nil {
		t.Fatalf("%v %v", ok, err)
	}
}

func TestReloadDisablesResumeAfterInvalidConfiguration(t *testing.T) {
	r := New(nil)
	defer r.Close()
	ctx := context.Background()
	if err := r.Reload(ctx, `rex.set("resume.trust.cat", {command={"/bin/cat"}, dir={"/"}})`); err != nil {
		t.Fatal(err)
	}
	if _, got := r.ResumePolicy().Check([]string{"cat"}, "/bin/cat", "/"); len(got) != 1 || got[0] != "/bin/cat" {
		t.Fatal("loaded rule did not accept the configured executable")
	}
	if err := r.Reload(ctx, `rex.set("resume.trust.cat", {command={"cat"}})`); err == nil || r.ResumePolicy().Enabled() {
		t.Fatal("invalid reload left resume enabled")
	}
}
