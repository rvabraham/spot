package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestWindowsNamedPipeServer(t *testing.T) {
	root := t.TempDir()
	t.Setenv("SPOT_RUNTIME_DIR", root)
	t.Setenv("SPOT_SERVER", "")
	t.Setenv("SPOT_CONFIG", filepath.Join(root, "missing-init.lua"))
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	done := make(chan error, 1)
	go func() {
		app := App{IO: IO{Stdout: new(bytes.Buffer), Stderr: new(bytes.Buffer)}}
		done <- app.Run(ctx, "spot", []string{"server", "run", "--state-dir", root})
	}()
	var status bytes.Buffer
	app := App{IO: IO{Stdout: &status}}
	for {
		status.Reset()
		err := app.Run(ctx, "spot", []string{"server", "status", "--json"})
		if err == nil {
			break
		}
		select {
		case err := <-done:
			t.Fatalf("server stopped before becoming ready: %v", err)
		case <-ctx.Done():
			t.Fatalf("named pipe did not become ready: %v", err)
		case <-time.After(10 * time.Millisecond):
		}
	}
	var report statusReport
	if err := json.Unmarshal(status.Bytes(), &report); err != nil || len(report.Listeners) != 1 || report.Listeners[0].Transport != "named_pipe" {
		t.Fatalf("unexpected status: %s (%v)", &status, err)
	}
	status.Reset()
	if err := app.Run(ctx, "spot", []string{"server", "start", "--state-dir", root, "--json"}); err != nil || !bytes.Contains(status.Bytes(), []byte(`"started":false`)) {
		t.Fatalf("unexpected start result: %s (%v)", &status, err)
	}
	status.Reset()
	if err := app.Run(ctx, "spot", []string{"-S", report.Listeners[0].Endpoint, "api", "call", "server.whoami"}); err != nil || !bytes.Contains(status.Bytes(), []byte(`"kind":"windows_peer"`)) {
		t.Fatalf("unexpected principal: %s (%v)", &status, err)
	}
	status.Reset()
	if err := app.Run(ctx, "spot", []string{"new", "native"}); err != nil {
		t.Fatal(err)
	}
	for _, launch := range [][]string{{"--shell", "none"}, {}} {
		args := append([]string{"run", "-s", "native", "--keep-open", "--wait", "--label", "console"}, launch...)
		args = append(args, "--", "cmd.exe", "/d", "/c", "echo conpty-output & exit 7")
		if err := app.Run(ctx, "spot", args); err == nil || !bytes.Contains([]byte(err.Error()), []byte("exit status 7")) {
			t.Fatalf("unexpected command exit: %v", err)
		}
		status.Reset()
		if err := app.Run(ctx, "spot", []string{"capture", "-s", "native", "-b", "console"}); err != nil || !bytes.Contains(status.Bytes(), []byte("conpty-output")) {
			t.Fatalf("unexpected capture: %q (%v)", status.String(), err)
		}
		if err := app.Run(ctx, "spot", []string{"block", "close", "-s", "native", "console"}); err != nil {
			t.Fatal(err)
		}
	}
	if err := app.Run(ctx, "spot", []string{"server", "stop"}); err != nil {
		t.Fatal(err)
	}
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(root, "sessions.json")); err != nil {
		t.Fatal(err)
	}
}
