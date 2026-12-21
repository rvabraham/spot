package http

import (
	"context"

	"github.com/rvabraham/spot/server/internal/session"
	"github.com/rvabraham/spot/server/internal/sessionapi"
)

func (r *Registry) describeBlock(_ context.Context, sess *session.Session, target blockTarget) (any, error) {
	return sessionapi.DescribeBlock(sess.Record(), target.BlockID, r.blocks)
}

type blockView = sessionapi.BlockView
type sessionViewResult = sessionapi.ViewResult
type viewBounds = sessionapi.ViewBounds
