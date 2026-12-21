package http

import (
	"context"
	"slices"

	"github.com/rvabraham/spot/server/internal/server"
	"github.com/rvabraham/spot/server/internal/session"
	"github.com/rvabraham/spot/server/sdk/apitypes"
)

type targetResult = server.TargetResult
type targetCompletion = server.TargetCompletion

func (s *SessionControl) targetRoutes() *server.Targets {
	targets := server.NewTargets(func() []session.Record {
		s.mu.RLock()
		list := slices.Clone(s.sessions)
		s.mu.RUnlock()
		records := make([]session.Record, 0, len(list))
		for _, sess := range list {
			records = append(records, sess.Record())
		}
		return records
	}, func(id apitypes.SessionID) []server.ClientView {
		clients := s.fixture.clientsFor(id, false)
		out := make([]server.ClientView, 0, len(clients))
		for _, c := range clients {
			view := server.ClientView{ClientID: c.ID}
			if c.Info != nil {
				view.Info.Label = c.Info.Label
			}
			out = append(out, view)
		}
		return out
	})
	if s.apiRevision == PreviewRevision {
		return targets.WithLayers()
	}
	return targets
}

func (s *SessionControl) resolveTargets(ctx context.Context, in server.TargetResolveInput) (any, error) {
	return s.targetRoutes().Resolve(ctx, in)
}

func (s *SessionControl) completeTargets(ctx context.Context, in server.TargetCompleteInput) (any, error) {
	return s.targetRoutes().Complete(ctx, in)
}
