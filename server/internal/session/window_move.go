package session

import (
	"errors"
	"fmt"
	"slices"

	"github.com/rvabraham/spot/server/sdk/apitypes"
)

// ? The sentinel name is inferred.
var ErrWindowClosing = errors.New("window is closing")

func (s *Session) MoveWindow(id, beforeID apitypes.WindowID) (uint64, error) {
	if id.IsZero() {
		return 0, validationErrorf("window_id is required")
	}
	if id == beforeID {
		return 0, validationErrorf("before_window_id must identify a different window")
	}
	s.mu.Lock()
	if s.state != 0 {
		s.mu.Unlock()
		return 0, ErrSessionClosing
	}
	from := slices.IndexFunc(s.windows, func(w *Window) bool { return w.id == id })
	if from < 0 {
		s.mu.Unlock()
		return 0, &WindowNotFoundError{WindowID: id}
	}
	window := s.windows[from]
	if window.closing.Load() {
		s.mu.Unlock()
		return 0, fmt.Errorf("%w: %s", ErrWindowClosing, id)
	}
	to := len(s.windows) - 1
	if !beforeID.IsZero() {
		to = slices.IndexFunc(s.windows, func(w *Window) bool { return w.id == beforeID })
		if to < 0 {
			s.mu.Unlock()
			return 0, &WindowNotFoundError{WindowID: beforeID, Before: true}
		}
		if s.windows[to].closing.Load() {
			s.mu.Unlock()
			return 0, fmt.Errorf("%w: %s", ErrWindowClosing, beforeID)
		}
		if from < to {
			to--
		}
	}
	if from == to {
		revision := s.viewRevision
		s.mu.Unlock()
		return revision, nil
	}
	var active *Window
	if s.active >= 0 && s.active < len(s.windows) {
		active = s.windows[s.active]
	}
	if from < to {
		copy(s.windows[from:to], s.windows[from+1:to+1])
	} else {
		copy(s.windows[to+1:from+1], s.windows[to:from])
	}
	s.windows[to] = window
	if index := slices.Index(s.windows, active); index >= 0 {
		s.active = index
	}
	s.viewRevision++
	s.emitActiveWindowChangedLocked()
	revision := s.viewRevision
	s.mu.Unlock()
	s.emitEvent(apitypes.SessionViewChanged{Revision: revision})
	return revision, nil
}
