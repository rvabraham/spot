package session

import (
	"context"
	"errors"
	"io"
	"sync/atomic"
)

type blockCallGate struct {
	calls    atomic.Int32
	waiting  atomic.Bool
	snapshot chan struct{}
	drained  chan struct{}
	running  chan struct{}
}

func (s *Session) enterCallLocked(block *Block) bool {
	s.waitSnapshotLocked(block)
	if block.state != 0 {
		return false
	}
	block.gate.calls.Add(1)
	return true
}

func (s *Session) exitCall(block *Block) {
	if block.gate.calls.Add(-1) != 0 || !block.gate.waiting.Load() {
		return
	}
	s.mu.Lock()
	if block.gate.drained != nil && block.gate.calls.Load() == 0 {
		close(block.gate.drained)
		block.gate.drained = nil
	}
	s.mu.Unlock()
}

func (s *Session) waitSnapshotLocked(block *Block) {
	for snapshot := block.gate.snapshot; snapshot != nil; snapshot = block.gate.snapshot {
		s.mu.Unlock()
		<-snapshot
		s.mu.Lock()
	}
}

func (s *Session) admitSnapshotLocked(ctx context.Context, block *Block) bool {
	for block.state == 0 && ctx.Err() == nil {
		if !block.attached {
			s.placementCond.Wait()
		} else if snapshot := block.gate.snapshot; snapshot != nil {
			s.mu.Unlock()
			select {
			case <-ctx.Done():
			case <-snapshot:
			}
			s.mu.Lock()
		} else {
			return true
		}
	}
	return false
}

// ? The byte stream is supplied by the clean block implementation; Spot's store
// and snapshot capability interfaces are separate.
type BlockSnapshotWriter interface {
	Snapshot(context.Context, io.Writer) error
}

type BlockSnapshotRestorer interface {
	RestoreSnapshot(context.Context, io.Reader) error
}

func (b *Block) Snapshot(ctx context.Context, dst io.Writer) error {
	writer, ok := b.impl.(BlockSnapshotWriter)
	if !ok {
		return errors.New("block does not support snapshots")
	}
	s := b.session
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	stop := context.AfterFunc(b.ctx, cancel)
	defer stop()
	wakeup := context.AfterFunc(ctx, func() {
		s.mu.Lock()
		s.placementCond.Broadcast()
		s.mu.Unlock()
	})
	defer wakeup()
	s.mu.Lock()
	if !s.admitSnapshotLocked(ctx, b) {
		s.mu.Unlock()
		if err := ctx.Err(); err != nil {
			return err
		}
		return ErrBlockNotFound
	}
	b.gate.snapshot = make(chan struct{})
	drained := s.drainCallsLocked(b)
	s.mu.Unlock()
	defer func() {
		s.mu.Lock()
		close(b.gate.snapshot)
		b.gate.snapshot = nil
		s.mu.Unlock()
	}()
	if drained != nil {
		select {
		case <-drained:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	return writer.Snapshot(ctx, dst)
}

func (s *Session) drainCallsLocked(block *Block) <-chan struct{} {
	block.gate.waiting.Store(true)
	if block.gate.calls.Load() == 0 {
		return nil
	}
	if block.gate.drained == nil {
		block.gate.drained = make(chan struct{})
	}
	return block.gate.drained
}
