package server

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/rvabraham/spot/server/internal/session"
	"github.com/rvabraham/spot/server/sdk/apitypes"
)

type BlockCreatorMismatchError struct {
	Creator      string
	Method       string
	BlockID      apitypes.BlockID
	BlockCreator string
}

func (e *BlockCreatorMismatchError) Error() string {
	return fmt.Sprintf("%s.%s is for %s blocks, but block %s is a %s block", e.Creator, e.Method, e.Creator, e.BlockID, e.BlockCreator)
}

func (*BlockCreatorMismatchError) ErrorCode() apitypes.ErrorCode { return "conflict" }

type BlockMethodInput struct {
	SessionID apitypes.SessionID `json:"session_id"`
	BlockID   apitypes.BlockID   `json:"block_id"`
	Method    string             `json:"method"`
	Args      json.RawMessage    `json:"args"`
}

type blockMethodHandler struct{ b *Blocks }

func newBlockMethodHandler(b *Blocks) *blockMethodHandler { return &blockMethodHandler{b} }

func (h *blockMethodHandler) MethodDesc() HelpMethod { return methodDescription("block.method", false) }

func (h *blockMethodHandler) ServeAPI(ctx context.Context, raw json.RawMessage) (any, error) {
	return h.b.serveMethod(ctx, raw, "")
}

func (b *Blocks) serveMethod(ctx context.Context, raw json.RawMessage, creator string) (any, error) {
	input, err := decodeBlockMethodInput(raw)
	if err != nil {
		return nil, err
	}
	return b.method(ctx, input, creator)
}

// ? Decode individual fields with encoding/json instead of scanning native JSON offsets.
func decodeBlockMethodInput(raw json.RawMessage) (BlockMethodInput, error) {
	var fields map[string]json.RawMessage
	var input BlockMethodInput
	if err := decodeAPIObject(raw, &fields); err != nil {
		return input, wrapBlockMethodDecodeError(err)
	}
	if !scanSessionIDField(fields["session_id"], &input.SessionID) ||
		!scanBlockIDField(fields["block_id"], &input.BlockID) ||
		!scanStringField(fields["method"], &input.Method) {
		return decodeBlockMethodInputFallback(raw)
	}
	input.Args = fields["args"]
	for name := range fields {
		switch name {
		case "session_id", "block_id", "method", "args":
		default:
			return decodeBlockMethodInputFallback(raw)
		}
	}
	return validateBlockMethodInput(input)
}

func scanSessionIDField(raw json.RawMessage, out *apitypes.SessionID) bool {
	return json.Unmarshal(raw, out) == nil && !out.IsZero()
}

func scanBlockIDField(raw json.RawMessage, out *apitypes.BlockID) bool {
	return json.Unmarshal(raw, out) == nil && !out.IsZero()
}

func scanStringField(raw json.RawMessage, out *string) bool {
	return json.Unmarshal(raw, out) == nil && *out != ""
}

func decodeBlockMethodInputFallback(raw json.RawMessage) (BlockMethodInput, error) {
	var input BlockMethodInput
	if err := decodeAPIObject(raw, &input); err != nil {
		return input, wrapBlockMethodDecodeError(err)
	}
	return validateBlockMethodInput(input)
}

func wrapBlockMethodDecodeError(err error) error {
	return &ClientActionError{Code: "bad_request", Err: err}
}

func validateBlockMethodInput(input BlockMethodInput) (BlockMethodInput, error) {
	if input.SessionID.IsZero() || input.BlockID.IsZero() || input.Method == "" {
		return input, errors.New("bad_request: session_id, block_id, and method are required")
	}
	args := bytes.TrimSpace(input.Args)
	if len(args) == 0 {
		input.Args = json.RawMessage("{}")
	} else if args[0] != '{' {
		return input, errors.New("bad_request: args must be an object")
	}
	return input, nil
}

func (b *Blocks) method(ctx context.Context, input BlockMethodInput, creator string) (any, error) {
	sess, ok := b.sessions.Lookup(input.SessionID)
	if !ok {
		return nil, &SessionNotFoundError{SessionID: input.SessionID}
	}
	if creator != "" {
		if block, ok := sess.Block(input.BlockID); ok && block.CreatorName() != creator {
			return nil, &BlockCreatorMismatchError{
				Creator: creator, Method: input.Method, BlockID: input.BlockID, BlockCreator: block.CreatorName(),
			}
		}
	}
	result, err := sess.CallBlockAPI(ctx, input.BlockID, creator, input.Method, input.Args)
	if errors.Is(err, session.ErrBlockUnavailable) {
		return nil, errors.Join(session.ErrBlockNotFound, err)
	}
	return result, err
}
