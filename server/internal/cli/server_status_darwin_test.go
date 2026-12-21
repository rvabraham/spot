package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	control "github.com/rvabraham/spot/server/internal/server/http"
)

func TestDarwinServerStatusUsesDefaultSocket(t *testing.T) {
	home, err := os.MkdirTemp("/tmp", "spot-status-")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(home)
	t.Setenv("HOME", home)
	t.Setenv("XDG_STATE_HOME", "")
	t.Setenv("SPOT_SERVER", "")
	root := filepath.Join(home, "Library", "Application Support", "spot")
	socket := filepath.Join(root, "server.sock")

	var out bytes.Buffer
	app := App{IO: IO{Stdout: &out, Stderr: io.Discard}}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	args := []string{"server", "status", "--autostart=false"}
	if err := app.Run(ctx, "spot", args); err == nil || !strings.Contains(err.Error(), "autostart is disabled") {
		t.Fatalf("status with no server: %v", err)
	}
	if _, err := os.Stat(root); !os.IsNotExist(err) {
		t.Fatalf("status with autostart disabled modified default state: %v", err)
	}
	if err := os.MkdirAll(root, 0700); err != nil {
		t.Fatal(err)
	}
	wait := make(chan error, 1)
	go func() {
		server := App{IO: IO{Stderr: io.Discard}}
		wait <- server.Run(ctx, "spot", []string{"server", "run", "--restore=false", "--listen", "unix://" + socket})
	}()
	defer func() {
		cancel()
		if err := <-wait; err != nil {
			t.Error(err)
		}
	}()
	for {
		if _, err := control.CallUnix(ctx, socket, "server.status", nil); err == nil {
			break
		}
		select {
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		case <-time.After(10 * time.Millisecond):
		}
	}
	endpoint := (&url.URL{Scheme: "unix", Path: socket}).String()
	if err := app.Run(ctx, "spot", args); err != nil || !strings.Contains(out.String(), "endpoint: "+endpoint) {
		t.Fatalf("status with an existing default server: %v, %q", err, out.String())
	}
	out.Reset()
	if err := app.Run(ctx, "spot", append(args, "--json")); err != nil {
		t.Fatal(err)
	}
	var report map[string]json.RawMessage
	if err := json.Unmarshal(out.Bytes(), &report); err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"endpoint", "log_path", "rex_version", "you", "device_policy"} {
		if report[key] == nil {
			t.Errorf("CLI status omitted %q", key)
		}
	}
	out.Reset()
	if err := app.Run(ctx, "spot", []string{"-S", endpoint, "server", "device-policy", "--check"}); err != nil {
		t.Fatalf("check running server policy: %v, %q", err, out.String())
	}
}
