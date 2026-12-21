package http

import (
	"context"

	"github.com/rvabraham/spot/server/internal/session"
	"github.com/rvabraham/spot/server/internal/sessionapi"
)

func (s *SessionControl) describeBlock(_ context.Context, sess *session.Session, target blockTarget) (any, error) {
	return sessionapi.DescribeBlock(sess.Record(), target.BlockID, s.registry.blocks, s.blockPresentation()...)
}

func (s *SessionControl) blockPresentation() []sessionapi.BlockPresentation {
	if s.apiRevision != PreviewRevision {
		return nil
	}
	return []sessionapi.BlockPresentation{func(block *blockView) {
		if block.HostID == "" {
			block.HostID = s.fixture.host
		}
		flavor := s.registry.flavorDetails[block.Flavor]
		block.UI, block.Drag, block.Drop = flavor.UI, flavor.Drag, flavor.Drop
	}}
}

type blockView = sessionapi.BlockView
type sessionViewResult = sessionapi.ViewResult
type viewBounds = sessionapi.ViewBounds
