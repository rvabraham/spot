package session

import (
	"slices"

	"github.com/rvabraham/spot/server/internal/layout"
	"github.com/rvabraham/spot/server/sdk/apitypes"
)

func (w *Window) FocusedBlock() (apitypes.BlockID, bool) {
	w.mu.RLock()
	defer w.mu.RUnlock()
	return w.focusedBlockLocked()
}

func (w *Window) focusedBlockLocked() (apitypes.BlockID, bool) {
	return w.layout.Resolve(w.focused)
}

func (w *Window) recordFocusLocked(ref layout.PaneRef) {
	w.focused = ref
	if id, ok := w.layout.Resolve(ref); ok {
		w.lastFocused[ref.LayerID] = id
		w.recentLayers = slices.DeleteFunc(w.recentLayers, func(id layout.LayerID) bool { return id == ref.LayerID })
		w.recentLayers = slices.Insert(w.recentLayers, 0, ref.LayerID)
		w.layout.RevealFocusedLayer(ref)
	}
	w.settleZoomLocked()
}

func (w *Window) focusChangedLocked(ref layout.PaneRef) bool {
	if w.focused == ref {
		return false
	}
	w.recordFocusLocked(ref)
	return true
}

func (w *Window) focusDirectionLocked(direction layout.Direction, wrap bool) bool {
	next, ok := w.layout.Goto(w.focused, direction)
	if !ok && wrap {
		next, ok = w.layout.WrapDirection(w.focused, direction)
	}
	return ok && w.focusChangedLocked(next)
}

func (w *Window) focusNextLocked(wrap bool) bool {
	ref, ok := w.layout.Next(w.focused, wrap)
	return ok && w.focusChangedLocked(ref)
}

func (w *Window) focusPreviousLocked(wrap bool) bool {
	ref, ok := w.layout.Previous(w.focused, wrap)
	return ok && w.focusChangedLocked(ref)
}

func (w *Window) blockRefLocked(id apitypes.BlockID) (layout.PaneRef, bool) {
	for _, ref := range w.layout.Panes() {
		if candidate, _ := w.layout.Resolve(ref); candidate == id {
			return ref, true
		}
	}
	return layout.PaneRef{}, false
}

func (w *Window) settleZoomLocked() {
	id, focused := w.focusedBlockLocked()
	if !focused || w.focused.LayerID == 0 || id != w.floatingZoom {
		w.floatingZoom = apitypes.BlockID{}
	}
	if !w.tiledZoom.IsZero() {
		ref, present := w.blockRefLocked(w.tiledZoom)
		if !focused || !present || ref.LayerID != 0 || w.focused.LayerID == 0 && id != w.tiledZoom {
			w.tiledZoom = apitypes.BlockID{}
		}
	}
}

func (w *Window) focusByIDLocked(id apitypes.BlockID) {
	refs := w.layout.Panes()
	if ref, ok := w.blockRefLocked(id); ok {
		w.recordFocusLocked(ref)
		return
	}
	if len(refs) > 0 {
		w.recordFocusLocked(refs[0])
	} else {
		w.focused = layout.PaneRef{}
		w.settleZoomLocked()
	}
}

func (s *Session) FocusedPlace() FocusPlace {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.active < 0 || s.active >= len(s.windows) {
		return FocusPlace{}
	}
	window := s.windows[s.active]
	id, _ := window.FocusedBlock()
	return FocusPlace{WindowID: window.id, BlockID: id}
}

func (s *Session) FocusedBlock() (*Block, bool) {
	return s.Block(s.FocusedPlace().BlockID)
}

func (s *Session) FocusBlock(id apitypes.BlockID) (uint64, error) {
	return s.focusPlacedBlock(id)
}

func (s *Session) focusPlacedBlock(id apitypes.BlockID) (uint64, error) {
	s.mu.Lock()
	if s.state != 0 {
		s.mu.Unlock()
		return 0, ErrSessionClosing
	}
	window, ref, ok := s.blockPlacement(id)
	if !ok {
		s.mu.Unlock()
		return 0, ErrBlockNotFound
	}
	index := slices.Index(s.windows, window)
	window.mu.Lock()
	changed := index != s.active || window.focused != ref
	if changed {
		window.recordFocusLocked(ref)
		s.active = index
		s.viewRevision++
	}
	window.mu.Unlock()
	revision := s.viewRevision
	s.emitActiveWindowChangedLocked()
	s.mu.Unlock()
	if changed {
		s.reconcileFocusAndEmitViewChange(revision)
	}
	return revision, nil
}

func (s *Session) FocusNextPane(wrap bool) (bool, uint64)     { return s.focusRelativePane(1, wrap) }
func (s *Session) FocusPreviousPane(wrap bool) (bool, uint64) { return s.focusRelativePane(-1, wrap) }

func (s *Session) FocusDirection(direction layout.Direction, wrap ...bool) (bool, uint64) {
	s.mu.Lock()
	if s.state != 0 || s.active < 0 || s.active >= len(s.windows) {
		revision := s.viewRevision
		s.mu.Unlock()
		return false, revision
	}
	window := s.windows[s.active]
	window.mu.Lock()
	ok := window.focusDirectionLocked(direction, len(wrap) > 0 && wrap[0])
	if ok {
		s.viewRevision++
	}
	window.mu.Unlock()
	revision := s.viewRevision
	s.mu.Unlock()
	if ok {
		s.reconcileFocusAndEmitViewChange(revision)
	}
	return ok, revision
}

func (s *Session) focusRelativePane(step int, wrap bool) (bool, uint64) {
	s.mu.Lock()
	if s.state != 0 || s.active < 0 || s.active >= len(s.windows) {
		revision := s.viewRevision
		s.mu.Unlock()
		return false, revision
	}
	window := s.windows[s.active]
	window.mu.Lock()
	var changed bool
	if step < 0 {
		changed = window.focusPreviousLocked(wrap)
	} else {
		changed = window.focusNextLocked(wrap)
	}
	if changed {
		s.viewRevision++
	}
	window.mu.Unlock()
	revision := s.viewRevision
	s.mu.Unlock()
	if changed {
		s.reconcileFocusAndEmitViewChange(revision)
	}
	return changed, revision
}

func (s *Session) reconcileFocusAndEmitViewChange(revision uint64) {
	s.reconcileFocus()
	s.emitEvent(apitypes.SessionViewChanged{Revision: revision})
}

func (s *Session) reconcileFocus() {
	// ? The SDK's block focus notification is represented by the optional observer.
	s.mu.Lock()
	var focused apitypes.BlockID
	if s.active >= 0 && s.active < len(s.windows) {
		focused, _ = s.windows[s.active].FocusedBlock()
	}
	s.focusedBlockID = focused
	s.mu.Unlock()
	if s.reconcilePaneFocus != nil {
		s.reconcilePaneFocus()
	}
}
