package session

import (
	"fmt"
	"slices"

	"github.com/rvabraham/spot/server/internal/layout"
	"github.com/rvabraham/spot/server/sdk/apitypes"
)

func (s *Session) holdClosingBlock(block *Block) closedBlock {
	entry := closedBlock{record: block.recordLocked()}
	if window, ref, ok := s.blockPlacement(block.id); ok {
		entry.window = window
		entry.anchor = window.closedPlaceLocked(ref)
		if ref.LayerID != 0 {
			entry.floating, entry.wasFloating = floatingLayerRect(window, ref.LayerID)
			if sibling, ok := window.blockRefLocked(entry.anchor); !ok || sibling.LayerID != ref.LayerID {
				entry.anchor = apitypes.BlockID{}
			}
		}
	}
	return entry
}

func (w *Window) closedPlaceLocked(ref layout.PaneRef) apitypes.BlockID {
	return w.neighboringBlockIDLocked(ref)
}

// ? Restore records rather than reviving a held native block.
func (s *Session) reopenBlockLocked(block *Block, entry closedBlock) error {
	if entry.window == nil {
		return nil
	}
	if entry.anchor.IsZero() {
		if entry.wasFloating && s.Window(entry.window.id) != nil {
			return entry.window.reopenLayerLocked(s, block.id, entry.floating)
		}
		return s.reopenInWindowLocked(block)
	}
	return s.reopenInPlaceLocked(block, entry)
}

func (s *Session) reopenInWindowLocked(block *Block) error {
	_, err := s.NewWindow(block.id)
	return err
}

func (s *Session) reopenInPlaceLocked(block *Block, entry closedBlock) error {
	_, err := entry.window.reopenBesideLocked(s, entry.anchor, block.id)
	return err
}

func (w *Window) reopenBesideLocked(s *Session, anchor, id apitypes.BlockID) (uint64, error) {
	return s.NewSplit(anchor, id)
}

// ? Recreate the saved bounds with a fresh fixture layer ID.
func (w *Window) reopenLayerLocked(s *Session, id apitypes.BlockID, rect layout.FloatingRect) error {
	_, _, err := s.NewLayer(w.id, rect, &NodeRecord{BlockID: id}, true)
	return err
}

func (s *Session) focusReopenedBlockLocked(id apitypes.BlockID) {
	for _, window := range s.windows {
		changed, _, _ := s.mutateWindowsLocked(window, func() bool {
			ref, ok := window.blockRefLocked(id)
			return ok && window.focusChangedLocked(ref)
		})
		if changed {
			return
		}
	}
}

func (s *Session) windowLimitErrLocked() error {
	if s.maxWindowsPerSession < 1 || len(s.windows) < s.maxWindowsPerSession {
		return nil
	}
	return fmt.Errorf("%w: the session already has its maximum of %d windows; close one before opening another", ErrLimitReached, s.maxWindowsPerSession)
}

func (s *Session) insertWindowLocked(window *Window, index int) {
	index = max(0, min(index, len(s.windows)))
	s.windows = slices.Insert(s.windows, index, window)
	if s.active < 0 {
		s.active = index
	} else if index <= s.active {
		s.active++
	}
	if s.state == 0 {
		s.emitToListeners(apitypes.WindowCreated{WindowID: window.id, Label: window.label})
	}
}
