package session

import "github.com/rvabraham/spot/server/sdk/apitypes"

func (s *Session) SwapBlocks(first, second apitypes.BlockID) (uint64, error) {
	s.mu.Lock()
	if s.state != 0 {
		s.mu.Unlock()
		return 0, ErrSessionClosing
	}
	if first == second {
		s.mu.Unlock()
		return 0, validationErrorf("blocks must be different")
	}
	a, ar, ok := s.blockPlacement(first)
	b, br, ok2 := s.blockPlacement(second)
	if !ok || !ok2 {
		s.mu.Unlock()
		return 0, ErrBlockNotFound
	}
	a.mu.Lock()
	if a != b {
		b.mu.Lock()
	}
	windows := []*Window{a}
	if a != b {
		windows = append(windows, b)
	}
	focus := make(map[*Window]apitypes.BlockID, len(windows))
	for _, w := range windows {
		focus[w], _ = w.focusedBlockLocked()
	}
	var activeFocus apitypes.BlockID
	if s.active >= 0 && s.active < len(s.windows) {
		activeFocus = focus[s.windows[s.active]]
	}
	var zoomed []apitypes.BlockID
	for _, w := range windows {
		if !w.tiledZoom.IsZero() {
			zoomed = append(zoomed, w.tiledZoom)
		}
		if !w.floatingZoom.IsZero() {
			zoomed = append(zoomed, w.floatingZoom)
		}
		w.tiledZoom, w.floatingZoom = apitypes.BlockID{}, apitypes.BlockID{}
	}
	a.layout.SetLeafValue(ar, second)
	b.layout.SetLeafValue(br, first)
	for _, w := range windows {
		id := focus[w]
		if _, ok := w.blockRefLocked(id); !ok {
			if w == a {
				id = second
			} else {
				id = first
			}
		}
		w.focusByIDLocked(id)
	}
	if activeFocus == first || activeFocus == second {
		destination := a
		if activeFocus == first {
			destination = b
		}
		destination.focusByIDLocked(activeFocus)
		for i, w := range s.windows {
			if w == destination {
				s.active = i
				break
			}
		}
	}
	for _, id := range zoomed {
		for _, w := range windows {
			if ref, ok := w.blockRefLocked(id); ok {
				if ref.LayerID == 0 {
					w.tiledZoom = id
				} else if ref == w.focused {
					w.floatingZoom = id
				}
			}
		}
	}
	for _, w := range windows {
		w.settleZoomLocked()
	}
	if a != b {
		b.mu.Unlock()
	}
	a.mu.Unlock()
	s.viewRevision++
	revision := s.viewRevision
	s.emitActiveWindowChangedLocked()
	s.mu.Unlock()
	s.reconcileFocusAndEmitViewChange(revision)
	return revision, nil
}
