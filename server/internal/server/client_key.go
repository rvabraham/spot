package server

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"time"

	"github.com/rvabraham/spot/server/internal/script/lualib"
	"github.com/rvabraham/spot/server/internal/session"
	"github.com/rvabraham/spot/server/sdk/apitypes"
)

type clientKeyInput struct {
	SessionID apitypes.SessionID `json:"session_id"`
	BlockID   apitypes.BlockID   `json:"block_id"`
	Key       json.RawMessage    `json:"key"`
	Prefix    []string           `json:"prefix"`
}

type clientKeyEvent struct {
	Key          *string `json:"key"`
	Mods         *string `json:"mods"`
	ConsumedMods *string `json:"consumed_mods"`
	Text         *string `json:"text"`
	Codepoint    *int32  `json:"unshifted_codepoint"`
	Composing    *bool   `json:"composing"`
	Action       *string `json:"action"`
}

type clientKeyOutput struct {
	Handled bool `json:"handled"`
}

// ? The fixture validates the event structure, not the complete native key grammar.
func decodeClientKeyInput(raw json.RawMessage) (clientKeyInput, clientKeyEvent, error) {
	var in clientKeyInput
	var key clientKeyEvent
	if err := decodeAPIObject(raw, &in); err != nil {
		return in, key, err
	}
	if err := decodeAPIObject(in.Key, &key); err != nil {
		return in, key, err
	}
	if in.SessionID.IsZero() || key.Key == nil || *key.Key == "" || key.Mods == nil || key.ConsumedMods == nil || key.Text == nil || key.Codepoint == nil || key.Composing == nil || key.Action == nil || !slices.Contains([]string{"press", "release", "repeat"}, *key.Action) {
		return in, key, actionErrorf("bad_request", "invalid key event or session_id")
	}
	for _, prefix := range in.Prefix {
		if prefix == "" || strings.TrimSpace(prefix) != prefix || strings.Contains(prefix, ">") {
			return in, key, actionErrorf("bad_request", "invalid key in prefix: %s", prefix)
		}
	}
	return in, key, nil
}

func (s *Stream) serveClientKey(ctx context.Context, raw json.RawMessage) (clientKeyOutput, error) {
	in, key, err := decodeClientKeyInput(raw)
	if err != nil {
		return clientKeyOutput{}, err
	}
	return s.clientKey(ctx, in, key)
}

func (s *Stream) allowedSession(id apitypes.SessionID) (*session.Session, error) {
	sess, ok := s.server.sessions.Lookup(id)
	if !ok {
		return nil, &SessionNotFoundError{SessionID: id}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if entry := s.attached[id]; s.eventScope == "" && (entry == nil || entry.session != sess) {
		return nil, actionErrorf("conflict", "client is not attached to session %s", id)
	}
	return sess, nil
}

func (s *Stream) clientKey(ctx context.Context, in clientKeyInput, key clientKeyEvent) (clientKeyOutput, error) {
	sess, err := s.allowedSession(in.SessionID)
	if err != nil {
		return clientKeyOutput{}, err
	}
	if in.BlockID.IsZero() {
		in.BlockID = sess.FocusedPlace().BlockID
	}
	if *key.Action != "release" {
		name := strings.TrimPrefix(*key.Key, "key_")
		if *key.Mods != "" {
			name = *key.Mods + "+" + name
		}
		sequence := strings.Join(append(in.Prefix, name), ">")
		call, cancel := context.WithTimeout(ctx, 5*time.Second)
		defer cancel()
		stop := context.AfterFunc(s.ctx, cancel)
		defer stop()
		runtimes := []*lualib.Runtime{&s.script}
		if config := s.server.config; config != nil {
			runtimes = append(runtimes, &config.runtime)
		}
		for _, runtime := range runtimes {
			handled, err := runtime.DispatchFunction(call, sequence)
			if handled || err != nil {
				return clientKeyOutput{Handled: handled}, err
			}
		}
	}
	if in.BlockID.IsZero() {
		return clientKeyOutput{}, nil
	}
	return clientKeyOutput{}, sess.SendBlockInput(ctx, in.BlockID, "key", in.Key)
}
