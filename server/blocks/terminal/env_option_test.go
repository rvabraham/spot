package terminal

import (
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
)

func TestCreatorRestoreUsesSavedDimensionsWithoutReplayingInput(t *testing.T) {
	raw, err := json.Marshal(ShellOptions{
		Shell: "none", Command: testShellCommand(),
		Size: &ResizeReq{Columns: 80, Rows: 24}, InitialInput: "exit\n",
	})
	if err != nil {
		t.Fatal(err)
	}
	size := ResizeReq{Columns: 101, Rows: 35}
	_, options, _, err := new(Creator).Restore(ShellFlavor, raw, size, nil)
	if err != nil {
		t.Fatal(err)
	}
	if options.Size == nil || *options.Size != size || options.InitialInput != "" {
		t.Fatalf("unexpected restored options: %+v", options)
	}
}

func TestCreatorCommand(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	if runtime.GOOS == "windows" {
		t.Setenv("USERPROFILE", home)
	}
	t.Setenv("SPOT_TERM", "xterm-test")
	creator := new(Creator)
	raw, err := json.Marshal(ShellOptions{
		Shell: "none", Command: testShellCommand(),
		CWD: filepath.Join(home, "missing"),
		Env: EnvVars{"HOME": {Value: "/child/home"}, "TERM": {Value: "override"},
			"TERM_PROGRAM": {Unset: true}, "PATH": {Value: "/custom"}, "PWD": {Value: "/wrong"}},
		PathPrepend: []string{"/first", "/second"},
	})
	if err != nil {
		t.Fatal(err)
	}
	cmd, _, childHome, err := creator.Create(ShellFlavor, raw, func() string { return "/forwarded.sock" })
	if err != nil {
		t.Fatal(err)
	}
	if cmd.Dir != home || childHome != "/child/home" ||
		!slices.Contains(cmd.Env, "TERM=xterm-test") || !slices.Contains(cmd.Env, "SSH_AUTH_SOCK=/forwarded.sock") {
		t.Fatalf("dir=%q child home=%q TERM/agent missing or incorrect", cmd.Dir, childHome)
	}
	if !slices.Contains(cmd.Env, "PATH="+strings.Join([]string{"/first", "/second", "/custom"}, string(filepath.ListSeparator))) ||
		!slices.Contains(cmd.Env, "TERM_PROGRAM=spot") {
		t.Fatal("PATH or protected TERM_PROGRAM missing")
	}
	if !slices.Contains(cmd.Env, "PWD="+home) || slices.Contains(cmd.Env, "PWD=/wrong") {
		t.Fatal("PWD does not reflect the command directory")
	}
	if _, _, _, err := creator.Create("unknown", raw, func() string {
		t.Fatal("agent lookup on unsupported flavor")
		return ""
	}); err == nil {
		t.Fatal("accepted unsupported flavor")
	}
}

func testShellCommand() []string {
	if runtime.GOOS == "windows" {
		return []string{os.Getenv("ComSpec"), "/d", "/c", "exit"}
	}
	return []string{"/bin/sh", "-c", "exit"}
}

func TestWindowsEnvironmentNames(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("Windows environment names are case-insensitive")
	}
	env := prependPath([]string{`Path=C:\Windows`, `home=C:\Users\child`}, []string{`C:\first`})
	if !slices.Contains(env, `PATH=C:\first;C:\Windows`) ||
		slices.Contains(env, `Path=C:\Windows`) || ChildHome(env, "") != `C:\Users\child` {
		t.Fatalf("unexpected environment: %v", env)
	}
}

func TestEnvVars(t *testing.T) {
	var vars EnvVars
	if err := json.Unmarshal([]byte(`{"EMPTY":"","DROP":null,"REMOVE":false,"NUMBER":1.25e2,"FRACTION":0.125}`), &vars); err != nil {
		t.Fatal(err)
	}
	vars.Set("REPLACE", "after")
	vars.Unset("DELETE")
	if got := vars.removed(); !slices.Equal(got, []string{"DELETE", "DROP", "REMOVE"}) {
		t.Fatal(got)
	}
	base := []string{"KEEP=value", "DROP=value", "REPLACE=before", "REMOVE=value", "DELETE=value"}
	got, err := vars.Apply(base)
	if err != nil || !slices.Equal(got, []string{"KEEP=value", "EMPTY=", "FRACTION=0.125", "NUMBER=125", "REPLACE=after"}) {
		t.Fatal(got, err)
	}
	data, err := json.Marshal(vars)
	if err != nil || string(data) != `{"DELETE":null,"DROP":null,"EMPTY":"","FRACTION":"0.125","NUMBER":"125","REMOVE":null,"REPLACE":"after"}` {
		t.Fatal(string(data), err)
	}
}

func TestEnvNameMatching(t *testing.T) {
	for _, test := range []struct {
		fold bool
		want []string
	}{
		{false, []string{"Drop=yes", "PATH=/bin", "Path=/custom"}},
		{true, []string{"Path=/custom"}},
	} {
		equal := envNameEqual(test.fold)
		env := keepRemoved([]string{"Drop=yes", "PATH=/bin"}, []string{"DROP"}, equal)
		env = setEnvWithMatch(env, "Path", EnvValue{Value: "/custom"}, equal)
		if !slices.Equal(env, test.want) {
			t.Errorf("fold=%t: got %v, want %v", test.fold, env, test.want)
		}
	}
}

func TestEnvVarsRejectsInvalidValues(t *testing.T) {
	for _, input := range []string{`{"":""}`, `{"A=B":""}`, `{"A\u0000":""}`, `{"A":"\u0000"}`, `{"A":true}`, `{"A":[]}`, `{"A":{}}`} {
		var vars EnvVars
		if err := json.Unmarshal([]byte(input), &vars); err != nil {
			t.Fatal(err)
		}
		if _, err := vars.Apply(nil); err == nil {
			t.Errorf("accepted %s", input)
		}
	}
}

func TestParseEnvVars(t *testing.T) {
	lookup := func(name string) (string, bool) { return "inherited", name == "COPY" }
	env, err := ParseEnvVars([]string{"A=one=two", "B=", "COPY", "A=last"}, lookup)
	if err != nil || env["A"].Value != "last" || env["B"].Value != "" || env["COPY"].Value != "inherited" {
		t.Fatal(env, err)
	}
	for _, item := range []string{"=value", "missing", "KEY=foo\x00bar"} {
		if _, err := ParseEnvVars([]string{item}, lookup); err == nil {
			t.Errorf("accepted %q", item)
		}
	}
}
