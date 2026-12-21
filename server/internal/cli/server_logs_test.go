package cli

import (
	"bytes"
	"crypto/sha256"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestCappedLogDropsOldRecords(t *testing.T) {
	f, err := os.CreateTemp(t.TempDir(), "log")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	w := limitLog(f, 8)
	for _, line := range []string{"first\n", "next\n", "ok\n"} {
		if _, err := fmt.Fprint(w, line); err != nil {
			t.Fatal(err)
		}
	}
	if got, err := os.ReadFile(f.Name()); err != nil || string(got) != "next\nok\n" {
		t.Fatalf("%q: %v", got, err)
	}
}

func TestServerLogs(t *testing.T) {
	state := t.TempDir()
	const endpoint = "unix:///tmp/spot-test.sock"
	t.Setenv("SPOT_SERVER", endpoint)
	dir := filepath.Join(state, "servers")
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, fmt.Sprintf("%x.log", sha256.Sum256([]byte(endpoint))))
	run := func(args ...string) (string, error) {
		var output bytes.Buffer
		cmd := NewRoot()
		cmd.SetOut(&output)
		cmd.SetArgs(append([]string{"server", "logs", "--state-dir", state}, args...))
		err := cmd.Execute()
		return output.String(), err
	}
	prefix, line := "first\n", strings.Repeat("x", (32<<10)+7)
	for _, suffix := range []string{"", "\n"} {
		want := line + "\nlast" + suffix
		if err := os.WriteFile(path, []byte(prefix+want), 0600); err != nil {
			t.Fatal(err)
		}
		if got, err := run("-n", "2"); err != nil || got != want {
			t.Fatalf("tail output length %d, want %d: %v", len(got), len(want), err)
		}
		if got, err := run("--all"); err != nil || got != prefix+want {
			t.Fatalf("full output length %d, want %d: %v", len(got), len(prefix+want), err)
		}
	}
	if _, err := run("-n", "0"); err == nil || err.Error() != "--lines must be greater than zero" {
		t.Fatal(err)
	}
	if _, err := run("-S", "https://example.invalid"); err == nil || !strings.Contains(err.Error(), "local unix://") {
		t.Fatal(err)
	}
}
