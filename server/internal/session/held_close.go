package session

import (
	"reflect"
	"slices"

	"github.com/rvabraham/spot/server/sdk/apitypes"
)

type HeldClose struct {
	session   *Session
	window    WindowRecord
	index     int
	blocks    []apitypes.BlockID
	remaining *WindowRecord
}

// ? Keep live implementations; restore a pane's exact layout only if its
// surviving topology has not been edited since close.
func (s *Session) HoldClose(id apitypes.BlockID, windowID apitypes.WindowID, keepLast, wholeWindow bool) (apitypes.BlockID, uint64, *HeldClose, error) {
	s.mu.Lock()
	if s.state != 0 {
		s.mu.Unlock()
		return id, 0, nil, ErrSessionClosing
	}
	var w *Window
	if !id.IsZero() {
		w, _, _ = s.blockPlacement(id)
	} else if windowID.IsZero() && s.active >= 0 {
		w = s.windows[s.active]
	} else {
		for _, candidate := range s.windows {
			if candidate.id == windowID {
				w = candidate
				break
			}
		}
	}
	if w == nil {
		s.mu.Unlock()
		if wholeWindow {
			return id, 0, nil, &WindowNotFoundError{WindowID: windowID}
		}
		id, rev, err := s.ClosePane(id, windowID, keepLast)
		return id, rev, nil, err
	}
	if id.IsZero() {
		id, _ = w.FocusedBlock()
	}
	if !wholeWindow && id.IsZero() {
		s.mu.Unlock()
		return id, 0, nil, ErrBlockNotFound
	}
	if !wholeWindow && keepLast && w.layout.Count() == 1 {
		s.mu.Unlock()
		return id, 0, nil, validationErrorf("cannot close the last pane")
	}
	h := &HeldClose{session: s, window: w.record(), index: slices.Index(s.windows, w)}
	if wholeWindow {
		for _, ref := range w.layout.Panes() {
			blockID, _ := w.layout.Resolve(ref)
			h.blocks = append(h.blocks, blockID)
		}
	} else {
		h.blocks = []apitypes.BlockID{id}
		s.removeBlockFromWindowsLocked(id, true)
	}
	for _, blockID := range h.blocks {
		s.blocks[blockID].placement = blockDetached
	}
	if wholeWindow || w.layout.Count() == 0 {
		w.closing.Store(true)
		s.removeWindowForCloseLocked(w, nil)
		s.emitActiveWindowChangedLocked()
		s.viewRevision++
	} else {
		record := w.record()
		h.remaining = &record
	}
	rev := s.viewRevision
	s.mu.Unlock()
	s.reconcileFocusAndEmitViewChange(rev)
	return id, rev, h, nil
}

func (h *HeldClose) Restore() (FocusPlace, error) {
	s := h.session
	s.mu.Lock()
	if s.state != 0 {
		s.mu.Unlock()
		return FocusPlace{}, ErrSessionClosing
	}
	for _, id := range h.blocks {
		if b := s.blocks[id]; b == nil || b.state != 0 || b.placement != blockDetached {
			s.mu.Unlock()
			return FocusPlace{}, ErrPlacementChanged
		}
	}
	var old *Window
	var oldBlocks []apitypes.BlockID
	index := h.index
	active := s.active
	if h.remaining != nil {
		index = slices.IndexFunc(s.windows, func(w *Window) bool { return w.id == h.window.WindowID })
		if index < 0 {
			s.mu.Unlock()
			return FocusPlace{}, ErrPlacementChanged
		}
		old = s.windows[index]
		current := old.record()
		if !sameWindowLayout(current, *h.remaining) {
			s.mu.Unlock()
			return FocusPlace{}, ErrPlacementChanged
		}
		h.window.Label = current.Label
		h.window.FocusedBlockID = h.blocks[0]
		h.window.Zoomed = false
		h.window.TiledZoomedBlockID = apitypes.BlockID{}
		for _, ref := range old.layout.Panes() {
			id, _ := old.layout.Resolve(ref)
			oldBlocks = append(oldBlocks, id)
			s.blocks[id].placement = blockDetached
		}
		s.windows = slices.Delete(s.windows, index, index+1)
		s.active = -1
	}
	w, err := s.restoreWindow(h.window, index)
	if err != nil {
		if old != nil {
			s.windows = slices.Insert(s.windows, index, old)
			s.active = active
			for _, id := range oldBlocks {
				s.blocks[id].placement = blockPlaced
			}
		}
		s.mu.Unlock()
		return FocusPlace{}, err
	}
	s.active = slices.Index(s.windows, w)
	s.viewRevision++
	rev := s.viewRevision
	s.emitActiveWindowChangedLocked()
	id, _ := w.FocusedBlock()
	s.mu.Unlock()
	s.reconcileFocusAndEmitViewChange(rev)
	return FocusPlace{WindowID: w.id, BlockID: id}, nil
}

func sameWindowLayout(a, b WindowRecord) bool {
	if !reflect.DeepEqual(a.Tiled.Root, b.Tiled.Root) || len(a.Floating) != len(b.Floating) {
		return false
	}
	for i, x := range a.Floating {
		y := b.Floating[i]
		if x.LayerID != y.LayerID || x.State != y.State || !reflect.DeepEqual(x.Rect, y.Rect) || !reflect.DeepEqual(x.Root, y.Root) {
			return false
		}
	}
	return true
}

func (h *HeldClose) Release() {
	for _, id := range h.blocks {
		s := h.session
		s.mu.Lock()
		if b := s.blocks[id]; b != nil && b.placement == blockDetached {
			_ = s.closeBlockLocked(id, false, false, false)
		} else {
			s.mu.Unlock()
		}
	}
}

func (h *HeldClose) IDs() []apitypes.BlockID { return slices.Clone(h.blocks) }
