package control

import (
	"bytes"
	"context"
	"io"
	"net"
	"sync/atomic"
	"testing"
)

func TestPingGateYieldsAfterPingFrame(t *testing.T) {
	gate := &pingGate{wake: make(chan struct{})}
	ctx := context.Background()
	if !gate.lockPing(ctx) {
		t.Fatal("could not acquire ping")
	}
	canceled, cancel := context.WithCancel(ctx)
	cancel()
	if gate.startMessage(canceled) {
		t.Fatal("message started while ping frame was pending")
	}
	reader, writer := net.Pipe()
	defer reader.Close()
	defer writer.Close()
	done := make(chan error, 1)
	go func() {
		w := meteredWriter{conn: writer, gate: gate}
		_, err := w.Write([]byte{0x89, 0})
		done <- err
	}()
	if _, err := io.ReadFull(reader, make([]byte, 2)); err != nil {
		t.Fatal(err)
	}
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if !gate.startMessage(ctx) {
		t.Fatal("message did not start before pong")
	}
	gate.finishMessage()
	gate.unlockPing()
}

func TestTrafficMetering(t *testing.T) {
	read, write := net.Pipe()
	defer read.Close()
	defer write.Close()
	var received atomic.Uint64
	reader := meteredConn{read, &received}
	writer := meteredWriter{conn: write}
	want := bytes.Repeat([]byte("message"), 2000)
	done := make(chan error, 1)
	go func() {
		_, err := writer.Write(want)
		done <- err
	}()
	got := make([]byte, len(want))
	if _, err := io.ReadFull(reader, got); err != nil {
		t.Fatal(err)
	}
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, want) || received.Load() != uint64(len(want)) || writer.sent.Load() != uint64(len(want)) {
		t.Fatalf("received=%d sent=%d", received.Load(), writer.sent.Load())
	}
}
