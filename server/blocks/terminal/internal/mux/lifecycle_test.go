package mux

import (
	"bytes"
	"io"
	"os"
	"testing"
	"time"
)

func TestGroundMutationsCoalesceAndWaitForOutput(t *testing.T) {
	var writes bytes.Buffer
	ground := false
	m := New(nil, WithVT(func(p []byte) {
		writes.Write(p)
		ground = true
	}, func() bool { return ground }))
	defer m.Close()
	var sizes []int
	for _, size := range []int{60, 80} {
		if err := m.Resize(ResizeAPC{Cols: size}, func() error {
			sizes = append(sizes, size)
			return nil
		}); err != nil {
			t.Fatal(err)
		}
	}
	m.mu.Lock()
	if len(sizes) != 0 {
		m.mu.Unlock()
		t.Fatalf("resize applied before ground: %v", sizes)
	}
	m.mu.Unlock()
	if _, err := m.Write([]byte("x")); err != nil {
		t.Fatal(err)
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if writes.String() != "x" || len(sizes) != 1 || sizes[0] != 80 {
		t.Fatalf("writes %q, sizes %v", writes.Bytes(), sizes)
	}
}

type testSuspender struct {
	data       []byte
	placements bool
}

func (s *testSuspender) Snapshot() ([]byte, error) { return s.data, nil }
func (s *testSuspender) Detach() error             { s.data = nil; return nil }
func (s *testSuspender) Restore(data []byte) error { s.data = data; return nil }
func (s *testSuspender) HasKittyPlacements() bool  { return s.placements }

func TestSuspendKeepsSnapshotOnDiskUntilRestore(t *testing.T) {
	dir := t.TempDir()
	s := &testSuspender{data: []byte("before"), placements: true}
	m := New(s.Snapshot, WithVT(func(p []byte) { s.data = append(s.data, p...) }, nil),
		WithIdleSuspend(0, dir, s))
	defer m.Close()
	if err := m.Suspend(); err == nil {
		t.Fatal("suspended with live Kitty placements")
	}
	s.placements = false
	if err := m.Suspend(); err != nil {
		t.Fatal(err)
	}
	if got, err := m.Peek(); err != nil || string(got) != "before" || !m.Suspended() {
		t.Fatalf("peek = %q, %v, suspended = %t", got, err, m.Suspended())
	}
	if usage := m.MemoryUsage(); usage.SnapshotInMemory || usage.SnapshotBytes != 6 {
		t.Fatalf("snapshot usage = %+v", usage)
	}
	if err := m.Inspect(func() error {
		if s.data != nil {
			t.Fatal("inspection restored a suspended terminal")
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := m.Write([]byte("-after")); err != nil || string(s.data) != "before-after" {
		t.Fatalf("restore and write: %q, %v", s.data, err)
	}
	if entries, err := os.ReadDir(dir); err != nil || len(entries) != 0 {
		t.Fatalf("snapshot cleanup: %v, %v", entries, err)
	}
}

func TestReaderParkingRequiresQuietUnpausedOutput(t *testing.T) {
	count := 0
	m := New(nil, WithReaderParking(time.Hour, func() { count++ }))
	defer m.Close()
	timer := m.parkTimer
	timer.timer.Stop()
	if _, err := m.Write([]byte("output")); err != nil {
		t.Fatal(err)
	}
	m.parkTimerFired(timer)
	if count != 0 || m.parkTimer == timer || m.parkTimer == nil {
		t.Fatal("output did not postpone parking")
	}
	timer = m.parkTimer
	timer.timer.Stop()
	m.parkTimerFired(timer)
	if count != 1 {
		t.Fatalf("park calls = %d", count)
	}
}

func TestCompleteDrainsClientAndPublishesExit(t *testing.T) {
	m := New(nil)
	defer m.Close()
	r, w := io.Pipe()
	defer r.Close()
	timer := time.AfterFunc(time.Second, func() { _ = r.Close() })
	defer timer.Stop()
	client, err := m.RegisterClient(w, 17)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := m.Write([]byte("output")); err != nil {
		t.Fatal(err)
	}
	exit := ChildExitedAPC{ExitCode: 3}
	m.Complete(exit)
	want := exit.Encode([]byte("output"), 17)
	if got, err := io.ReadAll(r); err != nil || !bytes.Equal(got, want) {
		t.Fatalf("client output %q, %v; want %q", got, err, want)
	}
	<-client.Done()
	if got := m.Wait(); got != exit {
		t.Fatalf("exit = %+v; want %+v", got, exit)
	}
}

func TestPTYCompletionFlushesHoldAndCancelsIncompleteVT(t *testing.T) {
	var writes bytes.Buffer
	ground := true
	m := New(nil, WithVT(func(p []byte) {
		writes.Write(p)
		ground = bytes.HasSuffix(p, []byte{0x18})
	}, func() bool { return ground }))
	defer m.Close()
	lease, err := m.RegisterLease(5, ResizeAPC{}, 256, func() {})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := m.WritePTY([]byte("text\x1b_Ga=t,t=f;"), func([]byte) {}); err != nil {
		t.Fatal(err)
	}
	exit := ChildExitedAPC{ExitCode: 2}
	m.Complete(exit)
	want := []byte("text\x1b_Ga=t,t=f;\x18")
	p, _, _, _ := lease.Chunk(0, 256)
	if !bytes.Equal(writes.Bytes(), want) || !bytes.Equal(p, exit.Encode(want, 5)) {
		t.Fatalf("VT %q, lease %q", writes.Bytes(), p)
	}
}

func TestCompressionRunsIncrementalPassUntilComplete(t *testing.T) {
	done := make(chan struct{})
	calls := 0
	m := New(nil, WithScrollbackCompression(time.Millisecond, func() uint64 { return 1 }, func() CompressionResult {
		calls++
		if calls < 2 {
			return CompressionPending
		}
		close(done)
		return CompressionComplete
	}, nil))
	defer m.Close()
	if _, err := m.Write([]byte("output")); err != nil {
		t.Fatal(err)
	}
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("incremental compression did not finish")
	}
	if _, err := m.Write([]byte("unchanged compression activity")); err != nil {
		t.Fatal(err)
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.compression.timer != nil {
		t.Fatal("unchanged activity rearmed compression")
	}
}
