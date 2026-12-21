package http

import (
	"context"
	"errors"
	"time"

	"github.com/rvabraham/spot/server/internal/server"
)

// EnableStop registers a foreground lifecycle callback before serving requests.
func (s *SessionControl) EnableStop(stop func()) { s.stop = stop }

func (s *SessionControl) SetExitEmpty(on bool) {
	s.mu.Lock()
	s.exitEmpty = on
	s.mu.Unlock()
}

func (s *SessionControl) maybeExitEmptyLocked() {
	if !s.exitEmpty || !s.hadSession || s.closed || s.stop == nil || len(s.sessions) != 0 || s.transitioning != 0 {
		return
	}
	s.fixture.mu.Lock()
	empty := len(s.fixture.clients) == 0
	s.fixture.mu.Unlock()
	if empty {
		s.closed = true
		s.stop()
	}
}

type stopResponse struct{ stop func() }

func (s *SessionControl) stopServer(_ context.Context, args struct {
	IfIdle bool `json:"if_idle"`
}) (any, error) {
	if s.stop == nil {
		return nil, errors.New("not_supported: embedded server cannot stop its host process")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return nil, errors.New("conflict: server is stopping")
	}
	if args.IfIdle {
		if len(s.sessions) != 0 || s.transitioning != 0 {
			return nil, errors.New("conflict: server has sessions")
		}
		s.fixture.mu.Lock()
		clients := len(s.fixture.clients)
		s.fixture.mu.Unlock()
		if clients > 1 {
			return nil, errors.New("conflict: other clients are connected")
		}
	}
	s.closed = true
	return stopResponse{s.stop}, nil
}

func stopAfterReply(ctx context.Context, stop func()) {
	go func() {
		timer := time.NewTimer(time.Second)
		defer timer.Stop()
		select {
		case <-ctx.Done():
		case <-timer.C:
		}
		stop()
	}()
}

func applePrivacyStatus(ctx context.Context, in server.ServerApplePrivacyStatusInput) (any, error) {
	return server.ApplePrivacyStatus(ctx, in)
}

func appleGrantFileAccess(ctx context.Context, in server.ServerAppleGrantFileAccessInput) (any, error) {
	return server.AppleGrantFileAccess(ctx, in)
}
