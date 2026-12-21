package server

import (
	"context"
	"errors"
	"log"

	"github.com/rvabraham/spot/server/sdk/apitypes"
)

type Blocks struct {
	sessions *Sessions
	log      *log.Logger
}

// ? The transport fixture owns the data authorizer.
func NewBlocks(sessions *Sessions, logger *log.Logger) *Blocks {
	if logger == nil {
		logger = log.Default()
	}
	return &Blocks{sessions: sessions, log: logger}
}

func (b *Blocks) Register(router *Router) {
	method := newBlockMethodHandler(b)
	router.methods["block.method"] = apiMethod{handler: method.ServeAPI, describe: method.MethodDesc}
	event := newBlockEventHandler(b)
	router.methods["block.event"] = apiMethod{handler: event.ServeAPI, ordered: true, describe: event.MethodDesc}
	router.methods["block.close"] = apiMethod{handler: typedHandler(b.close), ordered: true}
}

type BlockCloseInput struct {
	SessionID apitypes.SessionID `json:"session_id"`
	BlockID   apitypes.BlockID   `json:"block_id"`
	WindowID  apitypes.WindowID  `json:"window_id"`
	KeepLast  bool               `json:"keep_last"`
	Undoable  bool               `json:"undoable"`
}

type BlockCloseOutput struct {
	BlockID  apitypes.BlockID `json:"block_id"`
	Revision uint64           `json:"revision"`
}

// ? The fixture cannot determine client-owned undo eligibility at this layer.
func (b *Blocks) close(_ context.Context, in BlockCloseInput) (BlockCloseOutput, error) {
	if in.BlockID.IsZero() == in.WindowID.IsZero() {
		return BlockCloseOutput{}, errors.New("bad_request: specify exactly one of block_id and window_id")
	}
	sess, ok := b.sessions.Lookup(in.SessionID)
	if !ok {
		return BlockCloseOutput{}, &SessionNotFoundError{SessionID: in.SessionID}
	}
	id, revision, err := sess.ClosePane(in.BlockID, in.WindowID, in.KeepLast)
	if err != nil {
		return BlockCloseOutput{}, err
	}
	return BlockCloseOutput{BlockID: id, Revision: revision}, nil
}
