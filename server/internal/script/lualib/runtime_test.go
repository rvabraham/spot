package lualib

import (
	"context"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"testing"
	"time"

	lua "github.com/yuin/gopher-lua"
)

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
	dir := t.TempDir()
	command, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	if err := r.Reload(ctx, fmt.Sprintf(`rex.set("resume.trust.cat", {command={%q}, dir={%q}})`, command, dir)); err != nil {
		t.Fatal(err)
	}
	if _, got := r.ResumePolicy().Check([]string{filepath.Base(command)}, command, dir); len(got) != 1 || got[0] != command {
		t.Fatal("loaded rule did not accept the configured executable")
	}
	if err := r.Reload(ctx, `rex.set("resume.trust.cat", {command={"cat"}})`); err == nil || r.ResumePolicy().Enabled() {
		t.Fatal("invalid reload left resume enabled")
	}
}
