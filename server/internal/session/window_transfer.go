package session

import (
	"context"
	"errors"
	"slices"
	"sync"

	"github.com/rvabraham/spot/server/sdk/apitypes"
)

// ? The fixture transfers window and block records, not live SDK block handles.
type TransferredWindow struct {
	mu        sync.Mutex
	from      *Session
	entry     closedPlacement
	next      apitypes.WindowID
	wasActive bool
	done      bool
	adopting  bool
}

func (t *TransferredWindow) ID() apitypes.WindowID   { return t.entry.window.WindowID }
func (t *TransferredWindow) Next() apitypes.WindowID { return t.next }
func (t *TransferredWindow) WasActive() bool         { return t.wasActive }

func (t *TransferredWindow) Close() {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.done = true
}

func (s *Session) CheckAdoptWindow(t *TransferredWindow) error {
	if t == nil {
		return validationErrorf("transferred window is required")
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.checkAdoptWindowLocked(t)
}

func (s *Session) CheckWindowLanding(panes int, before apitypes.WindowID) error {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.state != 0 {
		return ErrSessionClosing
	}
	if err := s.windowLimitErrLocked(); err != nil {
		return err
	}
	if s.maxPanesPerWindow > 0 && panes > s.maxPanesPerWindow {
		return ErrLimitReached
	}
	_, err := s.windowLandingIndexLocked(before)
	return err
}

func (s *Session) windowLandingIndexLocked(before apitypes.WindowID) (int, error) {
	if before.IsZero() {
		return len(s.windows), nil
	}
	index := slices.IndexFunc(s.windows, func(w *Window) bool { return w.id == before })
	if index < 0 {
		return 0, &WindowNotFoundError{WindowID: before, Before: true}
	}
	return index, nil
}

func (s *Session) checkAdoptWindowLocked(t *TransferredWindow) error {
	if s.state != 0 {
		return ErrSessionClosing
	}
	if t.done || t.adopting || slices.ContainsFunc(s.windows, func(w *Window) bool { return w.id == t.ID() }) {
		return ErrPlacementChanged
	}
	if err := s.windowLimitErrLocked(); err != nil {
		return err
	}
	if s.maxPanesPerWindow > 0 && len(t.entry.blocks) > s.maxPanesPerWindow {
		return ErrLimitReached
	}
	for _, block := range t.entry.blocks {
		if s.blocks[block.BlockID] != nil || s.pendingBlocks[block.BlockID] != nil {
			return ErrPlacementChanged
		}
		if s.creators[block.CreatorName] == nil {
			return &BlockUnavailableError{BlockID: block.BlockID, Flavor: block.Flavor}
		}
	}
	return nil
}

func (s *Session) ReleaseWindow(id apitypes.WindowID) (*TransferredWindow, error) {
	s.mu.Lock()
	t, blocks, err := s.takeWindow(id, nil)
	if err != nil {
		s.mu.Unlock()
		return nil, err
	}
	revision := s.viewRevision
	s.mu.Unlock()
	s.focusOutHeld(revision)
	_ = s.releaseHeld(blocks)
	return t, nil
}

func (s *Session) focusOutHeld(revision uint64) { s.reconcileFocusAndEmitViewChange(revision) }

func (s *Session) releaseHeld(blocks *closingBlocks) error { return blocks.free() }

func (s *Session) ReturnWindow(ctx context.Context, t *TransferredWindow) (*Window, error) {
	if t == nil || t.from != s {
		return nil, validationErrorf("window was not released by this session")
	}
	return s.adoptWindow(ctx, t, nil, t.WasActive())
}

func (s *Session) AdoptWindow(ctx context.Context, t *TransferredWindow) (*Window, error) {
	return s.adoptWindow(ctx, t, nil, true)
}

func (s *Session) AdoptWindowAt(ctx context.Context, t *TransferredWindow, before apitypes.WindowID, focus bool) (*Window, error) {
	return s.adoptWindow(ctx, t, func() (int, error) {
		return s.windowLandingIndexLocked(before)
	}, focus)
}

func (s *Session) adoptWindow(ctx context.Context, t *TransferredWindow, landing func() (int, error), focus bool) (*Window, error) {
	if t == nil {
		return nil, validationErrorf("transferred window is required")
	}
	t.mu.Lock()
	s.mu.RLock()
	err := s.checkAdoptWindowLocked(t)
	s.mu.RUnlock()
	if err != nil {
		t.mu.Unlock()
		return nil, err
	}
	t.adopting = true
	t.mu.Unlock()
	var reopened []apitypes.BlockID
	w, err := s.reopenWindow(ctx, t.entry, func(item BlockRecord) error {
		return s.handOverBlock(ctx, item)
	}, &reopened, landing, focus)
	if err != nil {
		s.abandonAdoption(reopened)
	}
	t.mu.Lock()
	t.adopting = false
	t.done = t.done || err == nil
	t.mu.Unlock()
	return w, err
}

// ? Reads saved state through the destination factory instead of rebinding a live block.
func (s *Session) handOverBlock(ctx context.Context, item BlockRecord) error {
	_, err := s.restoreBlock(ctx, item)
	return err
}

func (s *Session) abandonAdoption(reopened []apitypes.BlockID) {
	for _, id := range reopened {
		if err := s.closeBlock(id, false); errors.Is(err, ErrSessionClosing) {
			break
		}
	}
}
