package server

import (
	"context"

	"github.com/rvabraham/spot/server/internal/session"
	"github.com/rvabraham/spot/server/sdk/apitypes"
)

type Persister interface {
	Checkpoint(apitypes.SessionID, *session.Block)
	Close(context.Context) error
}

func (s *Server) SetPersister(p Persister) {
	s.statusMu.Lock()
	defer s.statusMu.Unlock()
	if s.persisterClosed {
		return
	}
	s.persister = p
	if s.sessions == nil {
		return
	}
	var checkpoint *func(apitypes.SessionID, *session.Block)
	if p != nil {
		fn := p.Checkpoint
		checkpoint = &fn
	}
	s.sessions.checkpoint.Store(checkpoint)
}

func (s *Server) closePersister() error {
	s.statusMu.Lock()
	s.persisterClosed = true
	p := s.persister
	s.persister = nil
	if s.sessions != nil {
		s.sessions.checkpoint.Store(nil)
	}
	s.statusMu.Unlock()
	if p == nil {
		return nil
	}
	return p.Close(context.Background())
}

func (s *Server) Listen(emit func(event)) func() {
	return s.listeners.addFunc(func(ev event, _ *wireEvent) { emit(ev) }, nil)
}

func (s *Server) MarkReady() {
	s.readyOnce.Do(func() {
		s.readyMu.Lock()
		defer s.readyMu.Unlock()
		if s.ready == nil {
			s.ready = make(chan struct{})
		}
		close(s.ready)
	})
}

func (s *Server) Ready() <-chan struct{} {
	s.readyMu.Lock()
	defer s.readyMu.Unlock()
	if s.ready == nil {
		s.ready = make(chan struct{})
	}
	return s.ready
}
