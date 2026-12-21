package mux

import (
	"bytes"
	"errors"
	"io"
	"log/slog"
	"os"
	"time"
)

type Suspender interface {
	Snapshot() ([]byte, error)
	Detach() error
	Restore([]byte) error
	HasKittyPlacements() bool
}

func WithIdleSuspend(after time.Duration, dir string, backend Suspender) Option {
	return func(t *Terminal) { t.idleThreshold, t.suspendDir, t.suspender = after, dir, backend }
}

func WithLogger(logger *slog.Logger) Option { return func(t *Terminal) { t.logger = logger } }

type suspendedSnapshot struct {
	path  string
	data  []byte
	size  int
	modes any
}

func (s *suspendedSnapshot) open() (io.ReadCloser, error) {
	if s.path != "" {
		return os.Open(s.path)
	}
	return io.NopCloser(bytes.NewReader(s.data)), nil
}

func (s *suspendedSnapshot) read() ([]byte, error) {
	r, err := s.open()
	if err != nil {
		return nil, err
	}
	defer r.Close()
	p, err := io.ReadAll(io.LimitReader(r, int64(s.size)+1))
	if err == nil && len(p) != s.size {
		return nil, errors.New("suspended snapshot size changed")
	}
	return p, err
}

func (s *suspendedSnapshot) discard() {
	if s.path != "" {
		_ = os.Remove(s.path)
	}
	s.path, s.data, s.size = "", nil, 0
}

type diskCommit struct {
	dir  string
	data []byte
}

func (c diskCommit) run() (path string, err error) {
	f, err := os.CreateTemp(c.dir, "terminal-suspend-*")
	if err != nil {
		return "", err
	}
	path = f.Name()
	defer func() {
		if closeErr := f.Close(); err == nil {
			err = closeErr
		}
		if err != nil {
			_ = os.Remove(path)
			path = ""
		}
	}()
	if err := writeAll(f, c.data); err != nil {
		return path, err
	}
	return path, f.Sync()
}

func (t *Terminal) Suspend() error {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.suspendLocked()
}

func (t *Terminal) Suspended() bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.suspended != nil
}

func (t *Terminal) stampActivityLocked() {
	t.lastActivity = time.Now()
	t.armIdleTimerLocked()
}

func (t *Terminal) armIdleTimerLocked() {
	if t.idleTimer != nil {
		t.idleTimer.timer.Stop()
		t.idleTimer = nil
	}
	if t.idleThreshold > 0 && t.suspender != nil && !t.closed &&
		t.suspended == nil && len(t.clients)+len(t.leases) == 0 {
		timer := new(idleTimer)
		timer.timer = time.AfterFunc(t.idleThreshold, func() { t.guarded(func() { t.idleTimerFired(timer) }) })
		t.idleTimer = timer
	}
}

type idleTimer struct{ timer *time.Timer }

func (t *Terminal) idleTimerFired(timer *idleTimer) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.idleTimer != timer {
		return
	}
	t.idleTimer = nil
	if err := t.idleCheckLocked(); err != nil && t.logger != nil {
		t.logger.Debug("terminal suspension skipped", "error", err)
	}
}

func (t *Terminal) idleCheckLocked() error {
	if !t.closed && len(t.clients)+len(t.leases) == 0 && time.Since(t.lastActivity) >= t.idleThreshold {
		return t.suspendLocked()
	}
	return nil
}

func hasKittyPlacements(backend Suspender) bool { return backend.HasKittyPlacements() }

func (t *Terminal) suspendLocked() error {
	if t.closed {
		return errClosed
	}
	if t.suspended != nil {
		return nil
	}
	if t.suspender == nil || len(t.clients)+len(t.leases) != 0 || hasKittyPlacements(t.suspender) {
		return errors.New("terminal is not suspendable")
	}
	if t.kittyPrefix != 0 || len(t.graphics.held) != 0 {
		return errors.New("terminal is holding APC output")
	}
	if err := t.forceGroundMutationsLocked(); err != nil {
		return err
	}
	p, err := t.suspender.Snapshot()
	if err != nil {
		return err
	}
	if len(p) > 320<<20 {
		return errors.New("terminal snapshot exceeds limit")
	}
	s := &suspendedSnapshot{data: p, size: len(p)}
	if backend, ok := t.suspender.(interface{ Modes() any }); ok {
		s.modes = backend.Modes()
	}
	if t.parkReader != nil {
		t.parkReader()
	}
	if t.suspendDir != "" {
		if s.path, err = (diskCommit{t.suspendDir, p}).run(); err == nil {
			s.data = nil
		} else if t.logger != nil {
			t.logger.Warn("keeping suspended snapshot in memory", "error", err)
		}
	}
	if err := t.suspender.Detach(); err != nil {
		s.discard()
		return err
	}
	t.suspended = s
	t.armIdleTimerLocked()
	t.dropIdleCachesLocked()
	return nil
}

func (t *Terminal) dropIdleCachesLocked() { t.chunks = chunkPool{} }

func (t *Terminal) restoreLocked() error {
	if t.suspended == nil {
		return nil
	}
	if err := t.resumeFromSnapshotLocked(); err != nil {
		return err
	}
	t.discardSnapshotLocked()
	return nil
}

func (t *Terminal) resumeFromSnapshotLocked() error {
	data, err := t.suspended.read()
	if err != nil {
		return err
	}
	return t.suspender.Restore(data)
}

func (t *Terminal) discardSnapshotLocked() {
	if t.suspended != nil {
		t.suspended.discard()
		t.suspended = nil
	}
}

type MemoryUsage struct {
	Suspended                                                         bool
	EmulatorBytes, SnapshotBytes, OutputBufferBytes, OutputCacheBytes uint64
	SnapshotInMemory                                                  bool
}

func (m MemoryUsage) ResidentBytes() uint64 {
	total := m.EmulatorBytes + m.OutputBufferBytes + m.OutputCacheBytes
	if m.SnapshotInMemory {
		total += m.SnapshotBytes
	}
	return total
}

func (t *Terminal) MemoryUsage() MemoryUsage {
	t.mu.Lock()
	defer t.mu.Unlock()
	m := MemoryUsage{OutputCacheBytes: uint64(t.chunks.cachedBytes)}
	if t.pendingOutput != nil {
		m.OutputBufferBytes += uint64(cap(t.pendingOutput.data))
	}
	if t.readChunk != nil {
		m.OutputBufferBytes += uint64(cap(t.readChunk.data))
	}
	m.OutputBufferBytes += uint64(cap(t.graphics.held))
	for lease := range t.leases {
		m.OutputBufferBytes += uint64(cap(lease.ring)) + uint64(cap(lease.prefix))
	}
	for c := range t.clients {
		m.OutputBufferBytes += uint64(c.pending.dataBytesBudget)
	}
	if t.suspended != nil {
		m.Suspended = true
		m.SnapshotBytes = uint64(t.suspended.size)
		m.SnapshotInMemory = t.suspended.path == ""
	} else if backend, ok := t.suspender.(interface{ ResidentBytes() uint64 }); ok {
		m.EmulatorBytes = backend.ResidentBytes()
	}
	return m
}
