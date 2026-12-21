package cli

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"
)

func TestLinuxPersonalSocket(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("Linux defaults")
	}
	root := t.TempDir()
	t.Setenv("XDG_STATE_HOME", filepath.Join(root, "state"))
	t.Setenv("XDG_RUNTIME_DIR", "")
	t.Setenv("SPOT_RUNTIME_DIR", "")
	t.Setenv("SPOT_SERVER", "")
	for _, step := range []struct{ key, value, want string }{
		{"XDG_RUNTIME_DIR", "", "state/spot/run/server.sock"},
		{"XDG_RUNTIME_DIR", "runtime", "runtime/spot/server.sock"},
		{"SPOT_RUNTIME_DIR", "custom", "custom/server.sock"},
	} {
		if step.value != "" {
			t.Setenv(step.key, filepath.Join(root, step.value))
		}
		ep := &endpoint{}
		ep.useDefaultServer()
		want := "unix://" + filepath.Join(root, step.want)
		if ep.server != want || !ep.isLinuxPersonalServer() {
			t.Fatalf("%s: endpoint = %q, want %q", step.key, ep.server, want)
		}
	}
	socket, state, err := (serverRunOptions{restore: true}).lifecycleConfig()
	if err != nil || socket != filepath.Join(root, "custom", "server.sock") || state != filepath.Join(root, "state", "spot") {
		t.Fatalf("run defaults = %q, %q, %v", socket, state, err)
	}
	for _, dir := range []string{filepath.Dir(socket), state} {
		info, err := os.Stat(dir)
		if err != nil || info.Mode().Perm() != 0700 {
			t.Fatalf("private directory %s: %v, %v", dir, info, err)
		}
	}
	t.Setenv("SPOT_SERVER", "unix:///example/server.sock")
	ep := &endpoint{}
	ep.useDefaultServer()
	if ep.server != "unix:///example/server.sock" || ep.isLinuxPersonalServer() {
		t.Fatalf("explicit environment endpoint = %q", ep.server)
	}
}

func TestStopDoesNotActivateIdleSystemdSocket(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("Linux systemd socket")
	}
	root := t.TempDir()
	t.Setenv("PATH", root)
	t.Setenv("SPOT_SERVER", "")
	t.Setenv("SPOT_RUNTIME_DIR", "")
	t.Setenv("XDG_RUNTIME_DIR", root)
	const script = `#!/bin/sh
case "$*" in
  '--user is-active --quiet spot.socket') exit 0;;
  '--user show --property=MainPID --value spot.service') echo 0;;
  *) exit 1;;
esac
`
	if err := os.WriteFile(filepath.Join(root, "systemctl"), []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	cmd := NewRoot()
	var out bytes.Buffer
	cmd.SetOut(&out)
	cmd.SetArgs([]string{"server", "stop"})
	if err := cmd.ExecuteContext(ctx); err != nil || out.String() != "No Spot server was running\n" {
		t.Fatalf("stop = %q, %v", out.String(), err)
	}
}
