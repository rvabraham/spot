package server

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"unicode/utf8"

	"github.com/rvabraham/spot/server/sdk/apitypes"
)

type ClientSetLabelInput struct {
	Label *string `json:"label"`
}

func invalidClientSetLabelRequest(err error) error {
	return fmt.Errorf("bad_request: %w", err)
}

func (s *Stream) serveClientSetLabel(payload json.RawMessage) (struct{}, error) {
	var out struct{}
	if !utf8.Valid(payload) {
		return out, invalidClientSetLabelRequest(errors.New("label must be valid UTF-8"))
	}
	var in ClientSetLabelInput
	if err := decodeAPIObject(payload, &in); err != nil {
		return out, err
	}
	if in.Label == nil {
		return out, invalidClientSetLabelRequest(errors.New("label is required"))
	}
	trimmed := strings.TrimSpace(*in.Label)
	if len(trimmed) > 64 {
		return out, invalidClientSetLabelRequest(errors.New("label must be at most 64 bytes"))
	}
	label, err := apitypes.NormalizeLabel(apitypes.Label(trimmed))
	if err != nil {
		return out, invalidClientSetLabelRequest(err)
	}
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return out, errors.New("stream is closed")
	}
	changed := s.label != label.String()
	s.label = label.String()
	s.mu.Unlock()
	if changed {
		s.reportClientChanged()
	}
	return out, nil
}
