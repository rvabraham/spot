package server

import (
	"maps"
	"slices"

	"github.com/rvabraham/spot/server/sdk/apitypes"
)

type heldSession struct {
	state sessionState
	index int
}

// ? The fixture detaches its event listener but has no session-wide suspension hook.
func (s *Sessions) hold(id apitypes.SessionID) (restore func() error, release func(), ok bool) {
	s.mu.Lock()
	entry, ok := s.sessions[id]
	if !ok || !s.accepting {
		s.mu.Unlock()
		return nil, nil, false
	}
	index := slices.Index(s.order, id)
	if s.held == nil {
		s.held = make(map[apitypes.SessionID]*heldSession)
	}
	held := &heldSession{entry, index}
	s.held[id] = held
	delete(s.sessions, id)
	s.order = slices.Delete(s.order, index, index+1)
	s.signalActivityLocked()
	s.mu.Unlock()
	entry.unlisten()
	return func() error { return s.restore(id, held) }, func() { s.free(id, held) }, true
}

func (s *Sessions) restore(id apitypes.SessionID, held *heldSession) error {
	state := held.state
	state.unlisten = s.listen(state.session)
	s.mu.Lock()
	if !s.accepting {
		s.mu.Unlock()
		state.unlisten()
		return &SessionAdmissionClosedError{}
	}
	if s.held[id] != held {
		s.mu.Unlock()
		state.unlisten()
		return &SessionNotFoundError{SessionID: id}
	}
	s.sessions[id] = state
	s.order = slices.Insert(s.order, min(held.index, len(s.order)), id)
	delete(s.held, id)
	s.signalActivityLocked()
	s.mu.Unlock()
	return nil
}

func (s *Sessions) free(id apitypes.SessionID, held *heldSession) {
	s.mu.Lock()
	if s.held[id] != held {
		s.mu.Unlock()
		return
	}
	delete(s.held, id)
	s.closing++
	s.signalActivityLocked()
	s.mu.Unlock()
	defer s.finishClose()
	held.state.session.Close()
}

func (s *Sessions) freeHeld() {
	s.mu.RLock()
	held := maps.Clone(s.held)
	s.mu.RUnlock()
	for id, entry := range held {
		s.free(id, entry)
	}
}
