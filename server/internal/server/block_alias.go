package server

import (
	"encoding/json"
	"errors"
	"strings"
)

// ? Also discover fixture creators registered directly with sessions.
func (s *Server) blockMethodAlias(full string) (creator, method string, ok bool) {
	i := strings.LastIndexByte(full, '.')
	if i <= 0 || i == len(full)-1 || s.sessions == nil {
		return "", "", false
	}
	creator, method = full[:i], full[i+1:]
	if s.creators[creator] != nil {
		return creator, method, true
	}
	for _, sess := range s.sessions.All() {
		for candidate := range sess.Creators() {
			if candidate.Name() == creator {
				return creator, method, true
			}
		}
	}
	return "", "", false
}

// ? The fixture re-encodes the request instead of editing the original JSON spans.
func injectBlockMethod(raw json.RawMessage, method string) (json.RawMessage, error) {
	var fields map[string]json.RawMessage
	if err := decodeAPIObject(raw, &fields); err != nil {
		return nil, err
	}
	if current, exists := fields["method"]; exists {
		var name string
		if json.Unmarshal(current, &name) != nil || name != method {
			return nil, errors.New("bad_request: method does not match the alias")
		}
	}
	fields["method"], _ = json.Marshal(method)
	return json.Marshal(fields)
}
