package cli

import (
	"context"
	"errors"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/rvabraham/spot/server/internal/localendpoint"
)

func TestLaunchdServerPlist(t *testing.T) {
	got, err := launchdServerPlist("com.rvabraham.spot.server.example", []string{"/path & name/spot", "server", "run"}, []string{"PATH=/bin", "TEST=first", "TEST=<last>"}, "/tmp/a&b.log", "/tmp/a&b")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"<key>Label</key><string>com.rvabraham.spot.server.example</string>",
		"<string>/path &amp; name/spot</string>",
		"<key>PATH</key><string>/bin</string>",
		"<key>TEST</key><string>&lt;last&gt;</string>",
		"<key>StandardOutPath</key><string>/tmp/a&amp;b.log</string>",
		"<key>StandardErrorPath</key><string>/tmp/a&amp;b.log</string>",
		"<key>WorkingDirectory</key><string>/tmp/a&amp;b</string>",
		"<key>ProcessType</key><string>Interactive</string>",
		"<key>AbandonProcessGroup</key><true/>",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("plist missing %q", want)
		}
	}
	if strings.Contains(got, "first") || strings.Contains(got, "KeepAlive") || strings.Contains(got, "RunAtLoad") || strings.Contains(got, "Sockets") {
		t.Fatalf("unexpected plist contents: %s", got)
	}
}

func TestRemoveStaleServerSocket(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("macOS launchd startup")
	}
	dir, err := os.MkdirTemp("/tmp", "spot-stale-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	path := filepath.Join(dir, "server.sock")
	endpoint := localendpoint.Endpoint{Network: "unix", Address: path}
	listener, err := net.ListenUnix("unix", &net.UnixAddr{Name: path, Net: "unix"})
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	listener.SetUnlinkOnClose(false)
	if err := removeStaleServerSocket(context.Background(), endpoint); err == nil {
		t.Fatal("accepted an active socket")
	}
	if err := listener.Close(); err != nil {
		t.Fatal(err)
	}
	if err := removeStaleServerSocket(context.Background(), endpoint); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Lstat(path); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("stale socket still exists: %v", err)
	}
	if err := os.WriteFile(path, nil, 0600); err != nil {
		t.Fatal(err)
	}
	if err := removeStaleServerSocket(context.Background(), endpoint); err == nil {
		t.Fatal("accepted a regular file")
	}
}
