package cli

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"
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
