package server

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"

	"github.com/rvabraham/spot/server/sdk/apitypes"
)

type BlockEventInput struct {
	SessionID apitypes.SessionID `json:"session_id"`
	BlockID   apitypes.BlockID   `json:"block_id"`
	Event     json.RawMessage    `json:"event"`
}

type BlockEventOutput struct{}

type blockEventHandler struct{ b *Blocks }

func newBlockEventHandler(b *Blocks) *blockEventHandler { return &blockEventHandler{b} }

func (h *blockEventHandler) MethodDesc() HelpMethod { return methodDescription("block.event", false) }

func (h *blockEventHandler) ServeAPI(ctx context.Context, raw json.RawMessage) (any, error) {
	in, err := decodeBlockEventInput(raw)
	if err != nil {
		return nil, err
	}
	return h.b.event(ctx, in)
}

// ? Decode the fixture's raw envelope rather than scanning native JSON spans.
func decodeBlockEventInput(raw json.RawMessage) (BlockEventInput, error) {
	var fields map[string]json.RawMessage
	var in BlockEventInput
	if err := decodeAPIObject(raw, &fields); err != nil {
		return in, err
	}
	if !scanSessionIDField(fields["session_id"], &in.SessionID) || !scanBlockIDField(fields["block_id"], &in.BlockID) {
		return decodeBlockEventInputFallback(raw)
	}
	for name := range fields {
		switch name {
		case "session_id", "block_id", "event":
		default:
			return decodeBlockEventInputFallback(raw)
		}
	}
	in.Event = fields["event"]
	return in, nil
}

func decodeBlockEventInputFallback(raw json.RawMessage) (BlockEventInput, error) {
	var in BlockEventInput
	if err := decodeAPIObject(raw, &in); err != nil {
		return in, err
	}
	if in.SessionID.IsZero() || in.BlockID.IsZero() {
		return in, errors.New("bad_request: session_id and block_id are required")
	}
	return in, nil
}

func (b *Blocks) event(ctx context.Context, in BlockEventInput) (BlockEventOutput, error) {
	sess, ok := b.sessions.Lookup(in.SessionID)
	if !ok {
		return BlockEventOutput{}, &SessionNotFoundError{SessionID: in.SessionID}
	}
	kind, payload, err := DecodeBlockEventJSON(in.Event)
	if err != nil {
		return BlockEventOutput{}, err
	}
	return BlockEventOutput{}, sess.DispatchBlockEvent(ctx, in.BlockID, kind, payload)
}

// ? Use the raw event payload accepted by the clean block interface instead of native SDK event unions.
func DecodeBlockEventJSON(raw json.RawMessage) (string, json.RawMessage, error) {
	fields, name, ok := envelopeFields(raw)
	if ok && len(fields) == 2 {
		return decodeBlockEventPayload(name, fields["payload"])
	}
	return decodeBlockEventJSONFallback(raw)
}

func decodeBlockEventJSONFallback(raw json.RawMessage) (string, json.RawMessage, error) {
	var event struct {
		Type    string          `json:"type"`
		Payload json.RawMessage `json:"payload"`
	}
	if err := decodeAPIObject(raw, &event); err != nil {
		return "", nil, err
	}
	return decodeBlockEventPayload(event.Type, event.Payload)
}

func decodeBlockEventPayload(name string, payload json.RawMessage) (string, json.RawMessage, error) {
	switch name {
	case "key", "paste", "mouse", "wheel", "focus":
	default:
		return "", nil, errors.New("bad_request: invalid block input event type")
	}
	if body := bytes.TrimSpace(payload); len(body) == 0 {
		payload = json.RawMessage("{}")
	} else if body[0] != '{' {
		return "", nil, errors.New("bad_request: event payload must be an object")
	}
	return name, payload, nil
}
