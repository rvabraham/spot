package server

import (
	"slices"
	"sync"

	"github.com/rvabraham/spot/server/sdk/apitypes"
)

type focusPlace struct {
	session apitypes.SessionID
	window  apitypes.WindowID
	block   apitypes.BlockID
}

type focusVisit struct {
	seq   uint64
	place focusPlace
}

type focusFilter struct {
	session, notSession apitypes.SessionID
	window, notWindow   apitypes.WindowID
}

func (f focusFilter) matches(p focusPlace) bool {
	return (f.session.IsZero() || f.session == p.session) &&
		(f.notSession.IsZero() || f.notSession != p.session) &&
		(f.window.IsZero() || f.window == p.window) &&
		(f.notWindow.IsZero() || f.notWindow != p.window)
}

type focusHistory struct {
	mu     sync.Mutex
	next   uint64
	visits []focusVisit
}

func (h *focusHistory) record(place focusPlace) {
	if place.block.IsZero() {
		return
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	h.pushLocked(place)
}

func (h *focusHistory) pushLocked(place focusPlace) {
	const capacity = 64
	last := len(h.visits) - 1
	if last >= 0 && h.visits[last].place.block == place.block {
		h.visits[last].place = place
		return
	}
	index := slices.IndexFunc(h.visits, func(v focusVisit) bool { return v.place.block == place.block })
	if index < 0 && len(h.visits) == capacity {
		index = 0
	}
	if index >= 0 {
		h.visits = slices.Delete(h.visits, index, index+1)
	}
	h.next++
	h.visits = append(h.visits, focusVisit{h.next, place})
}

func (h *focusHistory) recent(id apitypes.SessionID, limit int) []focusPlace {
	h.mu.Lock()
	defer h.mu.Unlock()
	var result []focusPlace
	for i := len(h.visits) - 1; i >= 0 && len(result) < limit; i-- {
		if place := h.visits[i].place; place.session == id {
			result = append(result, place)
		}
	}
	return result
}

// ? The fixture attempts each matching visit without mutating its cursor history.
func (h *focusHistory) reverse(cursor uint64, filter focusFilter, land func(focusPlace) bool) (focusVisit, bool) {
	h.mu.Lock()
	visits := slices.Clone(h.visits)
	h.mu.Unlock()
	for i := len(visits) - 1; i >= 0; i-- {
		visit := visits[i]
		if (cursor == 0 || visit.seq < cursor) && filter.matches(visit.place) && land(visit.place) {
			return visit, true
		}
	}
	return focusVisit{}, false
}

type focusHistories struct {
	mu          sync.Mutex
	byPrincipal map[string]*focusHistory
}

// ? The clean caller supplies the principal rather than a native stream.
func (f *focusHistories) forKey(principal string, create bool) *focusHistory {
	if principal == "" {
		return nil
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	h := f.byPrincipal[principal]
	if h == nil && create {
		if f.byPrincipal == nil {
			f.byPrincipal = make(map[string]*focusHistory)
		}
		h = &focusHistory{}
		f.byPrincipal[principal] = h
	}
	return h
}

func (s *Sessions) RecordFocus(principal string, id apitypes.SessionID) {
	s.recordFocusAfter(principal, id)
}

func (s *Sessions) recordFocusAfter(principal string, id apitypes.SessionID) {
	if sess, ok := s.Lookup(id); ok {
		place := sess.FocusedPlace()
		s.recordFocus(principal, focusPlace{id, place.WindowID, place.BlockID})
	}
}

func (s *Sessions) recordFocus(principal string, place focusPlace) {
	if h := s.focus.forKey(principal, true); h != nil {
		h.record(place)
	}
}

func (s *Sessions) RecentFocus(principal string, id apitypes.SessionID, limit int) []focusPlace {
	return s.recentFocus(principal, id, limit)
}

// ? The fixture obtains the principal from the caller instead of a context stream.
func (s *Sessions) recentFocusFor(principal string, id apitypes.SessionID, limit int) []focusPlace {
	if principal == "" {
		return nil
	}
	return s.recentFocus(principal, id, limit)
}

func (s *Sessions) recentFocus(principal string, id apitypes.SessionID, limit int) []focusPlace {
	if h := s.focus.forKey(principal, false); h != nil {
		return h.recent(id, limit)
	}
	return nil
}

func (s *Sessions) focusRecordedPlace(place focusPlace) bool {
	sess, ok := s.Lookup(place.session)
	if !ok || sess.FocusedPlace().BlockID == place.block {
		return false
	}
	_, err := sess.FocusBlock(place.block)
	return err == nil
}

func (s *Sessions) reverseFocus(principal string, cursor uint64, filter focusFilter) (focusVisit, bool) {
	h := s.focus.forKey(principal, false)
	if h == nil {
		return focusVisit{}, false
	}
	return h.reverse(cursor, filter, s.focusRecordedPlace)
}
