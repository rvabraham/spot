package sshtunnel

import (
	"context"
	"errors"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"
)

func TestTunnelClassifiesChildFailure(t *testing.T) {
	file := filepath.Join(t.TempDir(), "ssh")
	script := "#!/bin/sh\nprintf 'Permission denied (publickey).\\nHost key verification failed.\\nConnection closed by host\\n' >&2\nexit 255\n"
	if err := os.WriteFile(file, []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	tunnel, err := Open(ctx, Spec{Destination: "fixture", RemoteSocket: "/tmp/remote.sock", SSHPath: file})
	if err != nil {
		t.Fatal(err)
	}
	defer tunnel.Close()
	for {
		select {
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		case event, ok := <-tunnel.Events():
			if !ok {
				t.Fatal("event channel closed before diagnostic")
			}
			if event.State == Reconnecting {
				var detail *Error
				var exit *exec.ExitError
				if !errors.As(event.Err, &detail) || detail.Kind != HostKey || detail.Detail != "Host key verification failed." || len(detail.Stderr) != 3 || !errors.As(event.Err, &exit) || exit.ExitCode() != 255 {
					t.Fatal(event.Err)
				}
				if stderr := tunnel.Stderr(); len(stderr) != 3 || stderr[1] != detail.Detail {
					t.Fatal(stderr)
				}
				return
			}
		}
	}
}

func TestTunnelReconnectAndCleanup(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	failures := make(chan chan struct{}, 2)
	start := func(ctx context.Context, _ Spec, addr *net.UnixAddr, _ *ring, watch *loginWatch) (<-chan error, error) {
		listener, err := net.ListenUnix("unix", addr)
		if err != nil {
			return nil, err
		}
		fail, done := make(chan struct{}), make(chan error, 1)
		watch.line("login fixture")
		failures <- fail
		go func() {
			select {
			case <-ctx.Done():
			case <-fail:
			}
			listener.Close()
			done <- errors.New("fixture stopped")
		}()
		return done, nil
	}
	watches := make(chan *recordLogin, 8)
	tunnel, err := open(ctx, Spec{Destination: "localhost", RemoteSocket: "/tmp/remote.sock", SSHPath: "fixture", MinRetryDelay: time.Millisecond, WatchLogin: func() LoginWatcher {
		w := new(recordLogin)
		watches <- w
		return w
	}}, start)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(tunnel.Close)
	wait := func(state State) {
		t.Helper()
		for {
			select {
			case event, ok := <-tunnel.Events():
				if !ok {
					t.Fatal("tunnel closed early")
				}
				if event.State == state {
					return
				}
			case <-ctx.Done():
				t.Fatal(ctx.Err())
			}
		}
	}
	wait(Ready)
	checkWatch := func() {
		t.Helper()
		watch := <-watches
		if len(watch.lines) != 1 || watch.lines[0] != "login fixture" || len(watch.ends) != 1 || watch.ends[0] != nil {
			t.Fatal(watch)
		}
	}
	checkWatch()
	first := tunnel.ReadyTime()
	conn, err := tunnel.Dial(ctx)
	if err != nil {
		t.Fatal(err)
	}
	conn.Close()
	close(<-failures)
	wait(Reconnecting)
	wait(Ready)
	checkWatch()
	if !tunnel.ReadyTime().After(first) || tunnel.LastError() == nil {
		t.Fatal("missing restart metadata")
	}
	tunnel.Close()
	if tunnel.State() != Closed {
		t.Fatal(tunnel.State())
	}
	if _, err := os.Stat(tunnel.Addr().String()); !errors.Is(err, os.ErrNotExist) {
		t.Fatal(err)
	}
}
