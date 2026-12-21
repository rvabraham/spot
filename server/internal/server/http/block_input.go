package http

import (
	"context"
	"encoding/json"
	"errors"
	"slices"

	"github.com/rvabraham/spot/server/blocks/terminal"
	"github.com/rvabraham/spot/server/internal/session"
)

type keyInput struct {
	Key       *string `json:"key"`
	Mods      *string `json:"mods"`
	Consumed  *string `json:"consumed_mods"`
	Text      *string `json:"text"`
	Codepoint *int32  `json:"unshifted_codepoint"`
	Composing *bool   `json:"composing"`
	Action    *string `json:"action"`
}

func validateKey(k keyInput) error {
	if k.Key == nil || k.Mods == nil || k.Consumed == nil || k.Text == nil || k.Codepoint == nil || k.Composing == nil || k.Action == nil ||
		*k.Key == "" || !slices.Contains([]string{"press", "release", "repeat"}, *k.Action) {
		return errors.New("bad_request: invalid key event")
	}
	return nil
}

func blockInput(ctx context.Context, sess *session.Session, args struct {
	blockTarget
	Event struct {
		Type    string          `json:"type"`
		Payload json.RawMessage `json:"payload"`
	} `json:"event"`
}) (any, error) {
	invalid := errors.New("bad_request: invalid block input event")
	var validate Method
	switch args.Event.Type {
	case "key":
		validate = decodeMethod(func(_ context.Context, k keyInput) (any, error) {
			return nil, validateKey(k)
		})
	case "paste":
		validate = decodeMethod(func(_ context.Context, p struct {
			Text *string `json:"text"`
		}) (any, error) {
			if p.Text == nil {
				return nil, invalid
			}
			return nil, nil
		})
	case "focus":
		validate = decodeMethod(func(_ context.Context, p struct {
			Action string `json:"action"`
		}) (any, error) {
			if p.Action != "in" && p.Action != "out" {
				return nil, invalid
			}
			return nil, nil
		})
	case "mouse":
		validate = decodeMethod(func(_ context.Context, p terminal.MouseEvent) (any, error) {
			return nil, p.Validate()
		})
	case "wheel":
		validate = decodeMethod(func(_ context.Context, p terminal.WheelEvent) (any, error) {
			return nil, p.Validate()
		})
	default:
		return nil, invalid
	}
	if _, err := validate(ctx, args.Event.Payload); err != nil {
		return nil, err
	}
	return struct{}{}, sess.SendBlockInput(ctx, args.BlockID, args.Event.Type, args.Event.Payload)
}
