package streamrelay

import (
	"context"
	"errors"
	"io"
	"net"
	"os"
	"path/filepath"
	"testing"
	"time"
)

type abortedStream struct {
	Stream
	aborted bool
}

func (s *abortedStream) Abort() error { s.aborted = true; return nil }

func TestDialCancellationAbortsStream(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	stream := &abortedStream{}
	if err := NewDialer("tcp", "127.0.0.1:1").Serve(ctx, stream); !errors.Is(err, context.Canceled) || !stream.aborted {
		t.Fatalf("%v; aborted=%v", err, stream.aborted)
	}
}

func TestListenerAbortsFailedOpen(t *testing.T) {
	conn, peer := net.Pipe()
	defer conn.Close()
	defer peer.Close()
	stream := &abortedStream{}
	listener := &Listener{open: func(context.Context, net.Addr) (Stream, error) {
		return stream, errors.New("fixture open failed")
	}}
	listener.handle(context.Background(), conn)
	if !stream.aborted {
		t.Fatal("failed open did not abort its stream")
	}
	if _, err := peer.Read(make([]byte, 1)); !errors.Is(err, io.EOF) {
		t.Fatalf("connection remained open: %v", err)
	}
}

func TestUnixListenerOwnsSocketUntilClose(t *testing.T) {
	dir, err := os.MkdirTemp("/tmp", "relay-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	address := filepath.Join(dir, "socket")
	ctx := context.Background()
	opener := func(context.Context) (Stream, error) { t.Error("unexpected open"); return nil, net.ErrClosed }
	listener, err := Listen(ctx, "unix", address, opener, 1, time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	if duplicate, err := Listen(ctx, "unix", address, opener, 1, time.Second); err == nil {
		_ = duplicate.Close()
		t.Fatal("second listener took existing socket")
	}
	if err := listener.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Lstat(address); !os.IsNotExist(err) {
		t.Fatalf("socket after close: %v", err)
	}
}

func TestUnixListenerReusesStaleSocket(t *testing.T) {
	dir, err := os.MkdirTemp("/tmp", "relay-")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(dir)
	path := filepath.Join(dir, "socket")
	old, err := net.ListenUnix("unix", &net.UnixAddr{Name: path, Net: "unix"})
	if err != nil {
		t.Fatal(err)
	}
	old.SetUnlinkOnClose(false)
	if err = old.Close(); err != nil {
		t.Fatal(err)
	}
	open := func(context.Context) (Stream, error) { return nil, net.ErrClosed }
	fresh, err := Listen(context.Background(), "unix", path, open, 1, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer fresh.Close()
	if err = os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(path, []byte("replacement"), 0600); err != nil {
		t.Fatal(err)
	}
	if err = fresh.Close(); err != nil {
		t.Fatal(err)
	}
	if b, err := os.ReadFile(path); err != nil || string(b) != "replacement" {
		t.Fatalf("%q %v", b, err)
	}
	if outsider, err := Listen(context.Background(), "unix", path, open, 1, 0); err == nil {
		outsider.Close()
		t.Fatal("non-socket removed")
	}
}

func TestForwardHalfClose(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	target, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer target.Close()
	go func() {
		conn, err := target.Accept()
		if err != nil {
			return
		}
		defer conn.Close()
		_ = conn.SetDeadline(time.Now().Add(2 * time.Second))
		data, err := io.ReadAll(conn)
		if err == nil {
			_, _ = conn.Write(append([]byte("got:"), data...))
		}
	}()
	listener, err := Listen(ctx, "tcp", "127.0.0.1:0", func(ctx context.Context) (Stream, error) {
		conn, err := NewDialer("tcp", target.Addr().String()).dial(ctx)
		if err != nil {
			return nil, err
		}
		return conn.(*net.TCPConn), nil
	}, 4, time.Second)
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- listener.Serve(ctx) }()
	defer func() {
		_ = listener.Close()
		if err := <-done; err != nil {
			t.Error(err)
		}
	}()
	conn, err := net.DialTCP("tcp", nil, listener.Addr().(*net.TCPAddr))
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(2 * time.Second))
	if _, err := io.WriteString(conn, "hello"); err != nil {
		t.Fatal(err)
	}
	if err := conn.CloseWrite(); err != nil {
		t.Fatal(err)
	}
	data, err := io.ReadAll(conn)
	if err != nil || string(data) != "got:hello" {
		t.Fatalf("%q %v", data, err)
	}
}
