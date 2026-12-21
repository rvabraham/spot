package session

import (
	"context"
	"errors"
	"sync"

	"github.com/rvabraham/spot/server/internal/layout"
	"github.com/rvabraham/spot/server/sdk/apitypes"
)

type closingBlock struct {
	block   *Block
	drained <-chan struct{}
}

type closingBlocks struct {
	session *Session
	blocks  []closingBlock
	counted bool
	once    sync.Once
	err     error
}

func (s *Session) selectClosingLocked(ids []apitypes.BlockID) []*Block {
	blocks := make([]*Block, 0, len(ids))
	for _, id := range ids {
		if b := s.blocks[id]; b != nil && b.state == 0 {
			blocks = append(blocks, b)
		}
	}
	return blocks
}

func (s *Session) closeBlocks(ids []apitypes.BlockID) error {
	s.mu.Lock()
	for s.state == 0 && s.waitForUnattachedLocked(ids) {
	}
	if s.state != 0 {
		s.mu.Unlock()
		return ErrSessionClosing
	}
	blocks := s.selectClosingLocked(ids)
	old := s.viewRevision
	for _, b := range blocks {
		s.removeBlockFromWindowsLocked(b.id, false)
	}
	batch := s.closeBlocksLocked(blocks)
	revision := s.viewRevision
	s.mu.Unlock()
	if revision != old {
		s.reconcileFocusAndEmitViewChange(revision)
	}
	return batch.free()
}

func (s *Session) closeBlocksLocked(blocks []*Block) *closingBlocks {
	batch := &closingBlocks{session: s}
	for _, b := range blocks {
		if b.state == 0 {
			batch.blocks = append(batch.blocks, closingBlock{b, s.markClosingLocked(b)})
		}
	}
	if len(batch.blocks) > 0 {
		s.blockCloses.Add(1)
		batch.counted = true
	}
	return batch
}

// ? Native attachment uses SDK leases; the fixture waits on its block attachment state.
func (s *Session) waitForUnattachedLocked(ids []apitypes.BlockID) bool {
	for _, id := range ids {
		if b := s.blocks[id]; b != nil && b.state == 0 && !b.attached {
			s.placementCond.Wait()
			return true
		}
	}
	return false
}

func (batch *closingBlocks) free() error {
	batch.once.Do(func() {
		if batch.counted {
			defer batch.session.blockCloses.Done()
		}
		batch.err = batch.freeBlocks()
	})
	return batch.err
}

func (batch *closingBlocks) freeBlocks() error {
	results := make([]error, len(batch.blocks))
	forEachBounded(len(batch.blocks), 4, func(i int) {
		block := batch.blocks[i]
		results[i] = batch.session.freeBlock(block.block, block.drained)
	})
	return errors.Join(results...)
}

func (batch *closingBlocks) freeAsync() <-chan error {
	done := make(chan error, 1)
	go func() { done <- batch.free(); close(done) }()
	return done
}

func (s *Session) closeBlocksTeardown(batch *closingBlocks) {
	_ = batch.free()
	s.blockCloses.Wait()
}

// ? Close reasons and background teardown policy are not yet modeled.
func (s *Session) CloseBlock(id apitypes.BlockID) error {
	return s.closeBlock(id, true)
}

type closedBlock struct {
	record      BlockRecord
	window      *Window
	anchor      apitypes.BlockID
	floating    layout.FloatingRect
	wasFloating bool
}

func (s *Session) closeBlock(id apitypes.BlockID, remember bool) error {
	s.mu.Lock()
	return s.closeBlockLocked(id, remember, false, false)
}

func (s *Session) ClosePane(id apitypes.BlockID, windowID apitypes.WindowID, keepLast bool) (apitypes.BlockID, uint64, error) {
	s.mu.Lock()
	if id.IsZero() {
		for _, w := range s.windows {
			if w.id == windowID {
				id, _ = w.FocusedBlock()
				break
			}
		}
	}
	err := s.closeBlockLocked(id, false, keepLast, true)
	return id, s.currentViewRevision(), err
}

func (s *Session) closeBlockLocked(id apitypes.BlockID, remember, keepLast, closeEmpty bool) error {
	if s.state != 0 {
		s.mu.Unlock()
		return ErrSessionClosing
	}
	block := s.blocks[id]
	if block == nil || block.state != 0 {
		s.mu.Unlock()
		return ErrBlockNotFound
	}
	entry := s.holdClosingBlock(block)
	if keepLast && entry.window != nil && entry.window.layout.Count() == 1 {
		s.mu.Unlock()
		return validationErrorf("cannot close the last pane")
	}
	batch := s.closeBlocksLocked([]*Block{block})
	s.removeBlockFromWindowsLocked(id, closeEmpty)
	if closeEmpty && entry.window != nil && entry.window.layout.Count() == 0 {
		entry.window.closing.Store(true)
		s.removeWindowForCloseLocked(entry.window, nil)
		s.emitActiveWindowChangedLocked()
	}
	revision := s.viewRevision
	s.mu.Unlock()
	s.reconcileFocusAndEmitViewChange(revision)
	err := batch.free()
	s.mu.Lock()
	if err == nil && remember && s.state == 0 {
		s.blockUndo = append(s.blockUndo, entry)
	}
	s.mu.Unlock()
	return err
}

// ? The clean landing uses a surviving pane as anchor, or opens a new window.
func (s *Session) UndoBlockClose(ctx context.Context) (*Block, error) {
	s.mu.Lock()
	if s.state != 0 {
		s.mu.Unlock()
		return nil, ErrSessionClosing
	}
	if len(s.blockUndo) == 0 {
		s.mu.Unlock()
		return nil, validationErrorf("nothing to undo")
	}
	last := len(s.blockUndo) - 1
	entry := s.blockUndo[last]
	s.blockUndo[last] = closedBlock{}
	s.blockUndo = s.blockUndo[:last]
	s.mu.Unlock()
	block, err := s.restoreBlock(ctx, entry.record)
	if err == nil {
		err = s.reopenBlockLocked(block, entry)
	}
	if err != nil {
		if block != nil {
			_ = s.closeBlock(block.id, false)
		}
		s.mu.Lock()
		if s.state == 0 {
			s.blockUndo = append(s.blockUndo, entry)
		}
		s.mu.Unlock()
		return nil, err
	}
	s.mu.Lock()
	revision := s.viewRevision
	s.focusReopenedBlockLocked(block.id)
	updated := s.viewRevision
	s.mu.Unlock()
	if updated != revision {
		s.reconcileFocusAndEmitViewChange(updated)
	}
	return block, nil
}

func (s *Session) markClosingLocked(block *Block) <-chan struct{} {
	block.state = 1
	delete(s.blocks, block.id)
	if s.state == 0 {
		s.emitToListeners(apitypes.BlockClosed{BlockID: block.id})
	}
	s.placementCond.Broadcast()
	return s.drainCallsLocked(block)
}

func (s *Session) freeBlock(block *Block, drained <-chan struct{}) error {
	if block.cancel != nil {
		block.cancel()
	}
	if block.loopDone != nil {
		<-block.loopDone
	}
	if drained != nil {
		<-drained
	}
	s.mu.Lock()
	s.waitSnapshotLocked(block)
	s.mu.Unlock()
	defer s.blockLimiter.release()
	if block.impl != nil {
		return block.impl.Close()
	}
	return nil
}

func forEachBounded(count, limit int, visit func(int)) {
	if count == 1 {
		visit(0)
		return
	}

	slots := make(chan struct{}, max(1, limit))
	var workers sync.WaitGroup
	for i := range count {
		slots <- struct{}{}
		// ? Spot calls WaitGroup.Go, which is unavailable at this module's Go version.
		workers.Add(1)
		go func() {
			defer workers.Done()
			defer func() { <-slots }()
			visit(i)
		}()
	}
	workers.Wait()
}
