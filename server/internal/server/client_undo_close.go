package server

import (
	"context"
	"encoding/json"

	"github.com/rvabraham/spot/server/sdk/apitypes"
)

func closeUndoFor(ctx context.Context, id apitypes.SessionID, undoable bool) *Stream {
	stream, _ := ctx.Value(requestingStreamKey{}).(*Stream)
	if !undoable || stream == nil || !stream.isAttached(id) {
		return nil
	}
	return stream
}

func (s *Stream) serveClientUndoClose(ctx context.Context, raw json.RawMessage) (undoCloseOutput, error) {
	if err := decodeAPIObject(raw, &struct{}{}); err != nil {
		return undoCloseOutput{}, err
	}
	return s.server.closeUndo.undoClose(ctx, s)
}
