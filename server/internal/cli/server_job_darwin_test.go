package cli

import (
	"context"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestDarwinDefaultServerEndpoint(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_STATE_HOME", "")
	t.Setenv("SPOT_SERVER", "")
	socket := filepath.Join(home, "Library", "Application Support", "spot", "server.sock")
	target := endpoint{}
	if got := target.serverEndpoint(); got != "unix://"+socket {
		t.Fatalf("default endpoint = %q", got)
	}
	t.Setenv("SPOT_SERVER", "unix:///tmp/an%20endpoint.sock")
	if got := target.serverEndpoint(); got != "unix:///tmp/an endpoint.sock" {
		t.Fatalf("environment endpoint = %q", got)
	}
	target.server = "https://example.test"
	if got := target.serverEndpoint(); got != target.server {
		t.Fatalf("explicit endpoint = %q", got)
	}
}

func TestDarwinServerJobPlist(t *testing.T) {
	socket := "/tmp/an endpoint.sock"
	label := serverJobLabel(socket)
	if !strings.HasPrefix(label, "io.github.rvabraham.spot.server.") || len(label) != len("io.github.rvabraham.spot.server.")+64 ||
		label == serverJobLabel("/tmp/other.sock") {
		t.Fatalf("unexpected endpoint label %q", label)
	}
	data := serverJobPlist(label, []string{"/some path/spot", "server", "run"}, "/tmp", "/tmp/server.log", map[string]string{"TEST": "<value&>"})
	cmd := exec.CommandContext(context.Background(), "/usr/bin/plutil", "-lint", "-")
	cmd.Stdin = strings.NewReader(data)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("invalid plist: %v: %s", err, out)
	}
	for _, field := range []string{"<key>Label</key>", "<key>ProgramArguments</key>", "<key>WorkingDirectory</key>", "<key>StandardOutPath</key>", "<key>StandardErrorPath</key>", "<key>EnvironmentVariables</key>", "&lt;value&amp;&gt;"} {
		if !strings.Contains(data, field) {
			t.Errorf("plist missing %q", field)
		}
	}
	for _, field := range []string{"KeepAlive", "RunAtLoad"} {
		if strings.Contains(data, field) {
			t.Errorf("plist includes %q", field)
		}
	}
}
