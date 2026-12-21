package sshtunnel

import (
	"context"
	"io"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestSSHShareMasterFixture(t *testing.T) {
	socket := os.Getenv("SPOT_TEST_MASTER_SOCKET")
	if socket == "" {
		return
	}
	listener, err := net.Listen("unix", socket)
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	_, _ = listener.Accept()
}

func TestSharedCommandLease(t *testing.T) {
	dir, err := os.MkdirTemp("/tmp", "rssh-")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(dir)
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	count := filepath.Join(dir, "count")
	t.Setenv("SPOT_TEST_SSH_BIN", self)
	t.Setenv("SPOT_TEST_SSH_COUNT", count)
	path := filepath.Join(dir, "ssh")
	script := `#!/bin/sh
case "$1" in
  -M)
    echo master >> "$SPOT_TEST_SSH_COUNT"
    export SPOT_TEST_MASTER_SOCKET="${5#ControlPath=}"
    exec "$SPOT_TEST_SSH_BIN" -test.run '^TestSSHShareMasterFixture$'
    ;;
  -S) test -S "$2";;
  *) test "$5" = ControlMaster=no && test -S "${7#ControlPath=}" && exec /bin/cat;;
esac
`
	if err := os.WriteFile(path, []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	cmd := Command{Destination: "fixture", SSHPath: path, Args: []string{"test"}}
	share, err := NewShare(cmd, dir, 80*time.Millisecond)
	if err != nil {
		t.Fatal(err)
	}
	defer share.Close()
	cmd.Share = share
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	a, err := cmd.Dial(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	if out, err := cmd.Output(ctx, strings.NewReader("through share"), nil); err != nil || string(out) != "through share" {
		t.Fatal(string(out), err)
	}
	time.Sleep(2 * share.idle)
	if _, err := os.Stat(share.path); err != nil {
		t.Fatal("master expired with an active lease:", err)
	}
	if _, err := io.WriteString(a, "dial"); err != nil {
		t.Fatal(err)
	}
	if err := a.(interface{ CloseWrite() error }).CloseWrite(); err != nil {
		t.Fatal(err)
	}
	if out, err := io.ReadAll(a); err != nil || string(out) != "dial" {
		t.Fatal(string(out), err)
	}
	for {
		if _, err := os.Stat(share.path); os.IsNotExist(err) {
			break
		}
		select {
		case <-ctx.Done():
			t.Fatal("master did not expire")
		case <-time.After(10 * time.Millisecond):
		}
	}
	if data, err := os.ReadFile(count); err != nil || string(data) != "master\n" {
		t.Fatal(string(data), err)
	}
}
