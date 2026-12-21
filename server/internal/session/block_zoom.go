package session

import (
	"slices"

	"github.com/rvabraham/spot/server/internal/layout"
	"github.com/rvabraham/spot/server/sdk/apitypes"
)

func (s *Session) ZoomBlock(id apitypes.BlockID, zoom bool) (uint64, error) {
	_, _, rev, err := s.SetBlockZoom(id, apitypes.WindowID{}, &zoom)
	return rev, err
}

func (s *Session) SetBlockZoom(id apitypes.BlockID, windowID apitypes.WindowID, zoom *bool) (apitypes.BlockID, bool, uint64, error) {
	if !id.IsZero() && !windowID.IsZero() {
		return id, false, 0, validationErrorf("block_id and window_id are mutually exclusive")
	}
	s.mu.Lock()
	if s.state != 0 {
		s.mu.Unlock()
		return id, false, 0, ErrSessionClosing
	}
	var window *Window
	var ref layout.PaneRef
	var ok bool
	if !id.IsZero() {
		window, ref, ok = s.blockPlacement(id)
	} else {
		index := s.active
		if !windowID.IsZero() {
			index = slices.IndexFunc(s.windows, func(w *Window) bool { return w.id == windowID })
		}
		if index < 0 || index >= len(s.windows) {
			s.mu.Unlock()
			return id, false, 0, ErrWindowNotFound
		}
		window = s.windows[index]
		window.mu.RLock()
		ref = window.focused
		id, ok = window.focusedBlockLocked()
		window.mu.RUnlock()
	}
	if !ok {
		s.mu.Unlock()
		return id, false, 0, ErrBlockNotFound
	}
	window.mu.Lock()
	index := slices.Index(s.windows, window)
	enable, changed := window.zoomBlockLocked(id, ref, zoom)
	if enable && windowID.IsZero() && s.active != index {
		s.active = index
		changed = true
	}
	window.mu.Unlock()
	if changed {
		s.viewRevision++
		s.emitActiveWindowChangedLocked()
	}
	revision := s.viewRevision
	s.mu.Unlock()
	if changed {
		s.reconcileFocusAndEmitViewChange(revision)
	}
	return id, enable, revision, nil
}

func (window *Window) zoomBlockLocked(id apitypes.BlockID, ref layout.PaneRef, zoom *bool) (bool, bool) {
	changed := false
	target := &window.tiledZoom
	if ref.LayerID != 0 {
		target = &window.floatingZoom
	}
	enable := *target != id
	if zoom != nil {
		enable = *zoom
	}
	if enable {
		changed = window.focused != ref || *target != id
		window.recordFocusLocked(ref)
		*target = id
	} else if *target == id {
		*target = apitypes.BlockID{}
		changed = true
	}
	return enable, changed
}

func (w *Window) zoomVisibleFocusLocked() bool {
	id, ok := w.focusedBlockLocked()
	return ok && ((!w.tiledZoom.IsZero() && id == w.tiledZoom) ||
		(!w.floatingZoom.IsZero() && id == w.floatingZoom))
}
