package mux

import (
	"io"
	"testing"
	"time"
)

func TestClientBootstrapAndOrderedFanout(t *testing.T) {
	m := New(func() ([]byte, error) { return []byte("snapshot"), nil })
	defer m.Close()
	r, w := io.Pipe()
	defer r.Close()
	client, err := m.RegisterClient(w, 5)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := m.Write([]byte("-first")); err != nil {
		t.Fatal(err)
	}
	if _, err := m.Write([]byte("-second")); err != nil {
		t.Fatal(err)
	}
	dst := make([]byte, len("snapshot-first-second"))
	if _, err := io.ReadFull(r, dst); err != nil || string(dst) != "snapshot-first-second" {
		t.Fatalf("stream = %q, %v", dst, err)
	}
	client.Close()
	select {
	case <-client.Done():
	case <-time.After(time.Second):
		t.Fatal("client writer did not stop")
	}
}

func TestSlowClientReleasesPausedWriter(t *testing.T) {
	m := New(func() ([]byte, error) { return []byte("bootstrap"), nil },
		WithMaxClientBacklogBytes(4), WithStalledClientTimeout(20*time.Millisecond))
	defer m.Close()
	r, w := io.Pipe()
	defer r.Close()
	client, err := m.RegisterClient(w, 0)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := m.Write([]byte("queued")); err != nil {
		t.Fatal(err)
	}
	written := make(chan error, 1)
	go func() {
		_, err := m.Write([]byte("finish"))
		written <- err
	}()
	select {
	case err := <-written:
		if err != nil || client.Err() != errStalled {
			t.Fatalf("resume: %v, client: %v", err, client.Err())
		}
	case <-time.After(time.Second):
		t.Fatal("writer stayed paused")
	}
}
