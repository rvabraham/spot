package session

import (
	"fmt"
	"iter"
	"slices"

	"github.com/rvabraham/spot/server/sdk/apitypes"
)

func (s *Session) windowsSnapshot() []*Window {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return append([]*Window(nil), s.windows...)
}

func (s *Session) Windows() iter.Seq[*Window] {
	return slices.Values(s.windowsSnapshot())
}

func (s *Session) Window(id apitypes.WindowID) *Window {
	s.mu.RLock()
	defer s.mu.RUnlock()
	for _, window := range s.windows {
		if window.id == id {
			return window
		}
	}
	return nil
}

func (s *Session) FocusedWindow() *Window {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.active < 0 {
		return nil
	}
	return s.windows[s.active]
}

func (s *Session) activeWindowOrErrLocked() (*Window, error) {
	if s.active < 0 || s.active >= len(s.windows) {
		return nil, ErrWindowNotFound
	}
	return s.windows[s.active], nil
}

type windowClosedError struct {
	WindowID apitypes.WindowID
}

func (e *windowClosedError) Error() string {
	return fmt.Sprintf("window %s closed during the request", e.WindowID)
}

func (e *windowClosedError) Is(target error) bool { return target == ErrPlacementChanged }

func (s *Session) SetWindowLabel(id apitypes.WindowID, label apitypes.Label) (uint64, error) {
	label, err := normalizeLabel(label)
	if err != nil {
		return 0, err
	}
	window := s.Window(id)
	if window == nil {
		return 0, &WindowNotFoundError{WindowID: id}
	}
	if label.IsZero() {
		label = defaultWindowLabel(id)
	}
	return s.mutateChosenWindow(window, func() bool {
		if window.label == label {
			return false
		}
		window.label = label
		s.emitToListeners(apitypes.WindowLabelChanged{WindowID: id, Label: label})
		return true
	})
}

func (s *Session) mutateChosenWindow(window *Window, mutate func() bool) (uint64, error) {
	s.mu.Lock()
	changed, rev, err := s.mutateWindows(window, mutate)
	s.mu.Unlock()
	if changed {
		s.emitEvent(apitypes.SessionViewChanged{Revision: rev})
	}
	return rev, err
}

// ? The fixture currently uses this mutation coordinator for one window at a time.
func (s *Session) mutateWindows(window *Window, mutate func() bool) (bool, uint64, error) {
	if s.state != 0 {
		return false, 0, ErrSessionClosing
	}
	if !slices.Contains(s.windows, window) {
		return false, 0, &WindowNotFoundError{WindowID: window.id}
	}
	if window.closing.Load() {
		return false, 0, fmt.Errorf("%w: %s", ErrWindowClosing, window.id)
	}
	return s.mutateWindowsLocked(window, mutate)
}

func (s *Session) mutateWindowsLocked(window *Window, mutate func() bool) (bool, uint64, error) {
	window.mu.Lock()
	defer window.mu.Unlock()
	changed := mutate()
	if changed {
		window.settleZoomLocked()
		s.viewRevision++
		s.emitActiveWindowChangedLocked()
	}
	return changed, s.viewRevision, nil
}

func (s *Session) FocusWindow(id apitypes.WindowID) (uint64, error) {
	if id.IsZero() {
		return 0, validationErrorf("window_id is required")
	}
	s.mu.Lock()
	if s.state != 0 {
		s.mu.Unlock()
		return 0, ErrSessionClosing
	}
	index := slices.IndexFunc(s.windows, func(w *Window) bool { return w.id == id })
	if index < 0 {
		s.mu.Unlock()
		return 0, &WindowNotFoundError{WindowID: id}
	}
	if index == s.active {
		revision := s.viewRevision
		s.mu.Unlock()
		return revision, nil
	}
	s.active = index
	s.viewRevision++
	s.emitActiveWindowChangedLocked()
	revision := s.viewRevision
	s.mu.Unlock()
	s.reconcileFocusAndEmitViewChange(revision)
	return revision, nil
}

func (s *Session) FocusNextWindow(wrap bool) (bool, uint64) {
	return s.focusRelativeWindow(1, wrap)
}

func (s *Session) FocusPreviousWindow(wrap bool) (bool, uint64) {
	return s.focusRelativeWindow(-1, wrap)
}

func (s *Session) focusRelativeWindow(step int, wrap bool) (bool, uint64) {
	s.mu.Lock()
	count := len(s.windows)
	index := s.active + step
	switch {
	case s.active < 0 || s.active >= count:
		index = s.active
	case index < 0 || index >= count:
		switch {
		case !wrap:
			index = s.active
		case step < 0:
			index = count - 1
		default:
			index = 0
		}
	}
	if index == s.active {
		revision := s.viewRevision
		s.mu.Unlock()
		return false, revision
	}
	s.active = index
	s.viewRevision++
	s.emitActiveWindowChangedLocked()
	revision := s.viewRevision
	s.mu.Unlock()
	s.reconcileFocusAndEmitViewChange(revision)
	return true, revision
}

func (s *Session) removeWindowLocked(window *Window) bool {
	index := slices.Index(s.windows, window)
	if index < 0 {
		return false
	}
	s.windows = append(s.windows[:index], s.windows[index+1:]...)
	if s.state == 0 {
		s.emitToListeners(apitypes.WindowClosed{WindowID: window.id})
	}
	switch {
	case len(s.windows) == 0:
		s.active = -1
	case index < s.active:
		s.active--
	case index == s.active && index >= len(s.windows):
		s.active = len(s.windows) - 1
	}
	return true
}
