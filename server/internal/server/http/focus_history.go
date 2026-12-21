package http

import (
	"context"
	"errors"

	"github.com/rvabraham/spot/server/internal/sessionapi"
)

func reverseFocus(ctx context.Context, filter sessionapi.FocusFilter) (any, error) {
	scope, _ := ctx.Value(connectionKey{}).(*connectionScope)
	if scope == nil {
		return nil, errors.New("control connection required")
	}
	if !filter.SessionID.IsZero() && scope.attached[filter.SessionID] == nil {
		return nil, errors.New("conflict: client is not attached")
	}
	return scope.focus.Reverse(scope.attached, filter), nil
}
