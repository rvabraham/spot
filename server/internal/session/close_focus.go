package session

import (
	"slices"

	"github.com/rvabraham/spot/server/internal/layout"
	"github.com/rvabraham/spot/server/sdk/apitypes"
)

func (w *Window) recentFocusLocked(recent []FocusPlace) (layout.PaneRef, bool) {
	for _, place := range recent {
		if place.WindowID == w.id {
			if ref, ok := w.blockRefLocked(place.BlockID); ok {
				return ref, true
			}
		}
	}
	return layout.PaneRef{}, false
}

type FocusPlace struct {
	WindowID apitypes.WindowID
	BlockID  apitypes.BlockID
}

func (s *Session) removeWindowForCloseLocked(window *Window, recent []FocusPlace) bool {
	index := slices.Index(s.windows, window)
	wasActive := index >= 0 && index == s.active
	if !s.removeWindowLocked(window) {
		return false
	}
	if wasActive {
		for _, place := range recent {
			for index, candidate := range s.windows {
				if candidate.id == place.WindowID {
					s.active = index
					candidate.mu.Lock()
					if ref, ok := candidate.recentFocusLocked(recent); ok {
						candidate.recordFocusLocked(ref)
					}
					candidate.mu.Unlock()
					return true
				}
			}
		}
	}
	return true
}
