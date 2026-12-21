package server

import (
	"bytes"
	"encoding/json"
	"errors"
	"slices"
	"sync"
)

type EventChange struct {
	Name      string
	At        uint32
	Downgrade func(json.RawMessage) (json.RawMessage, error)
}

// ? The clean registry accepts explicit body rewrites rather than SDK compatibility chains.
type ControlHistory struct {
	current uint32
	changes []EventChange
}

func newControlHistory(current uint32, changes []EventChange) *ControlHistory {
	changes = slices.Clone(changes)
	slices.SortStableFunc(changes, func(a, b EventChange) int {
		if a.At > b.At {
			return -1
		}
		if a.At < b.At {
			return 1
		}
		return 0
	})
	return &ControlHistory{current: current, changes: changes}
}

func (s *Server) ControlHistory() *ControlHistory { return s.history }

type wireEvent struct {
	encoded      json.RawMessage
	err          error
	mu           sync.Mutex
	located      bool
	name         string
	body         json.RawMessage
	outer, inner map[string]json.RawMessage
	translations map[translationKey]eventTranslation
}

type translationKey struct {
	history  *ControlHistory
	revision uint32
}

type eventTranslation struct {
	payload json.RawMessage
	err     error
}

func (e *wireEvent) payloadAt(history *ControlHistory, revision uint32) (json.RawMessage, error) {
	if e.err != nil {
		return nil, e.err
	}
	if history == nil || revision >= history.current {
		return bytes.Clone(e.encoded), nil
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	key := translationKey{history, revision}
	if result, ok := e.translations[key]; ok {
		return bytes.Clone(result.payload), result.err
	}
	if !e.located {
		e.locate()
	}
	result, err := e.translate(history, revision)
	if e.translations == nil {
		e.translations = make(map[translationKey]eventTranslation)
	}
	e.translations[key] = eventTranslation{result, err}
	return bytes.Clone(result), err
}

// ? The fixture decodes JSON objects instead of caching byte offsets into the wire value.
func (e *wireEvent) locate() {
	e.located = true
	fields, name, ok := envelopeFields(e.encoded)
	if !ok {
		return
	}
	e.outer, e.name, e.body = fields, name, fields["payload"]
	if name == "session_event" {
		var inner map[string]json.RawMessage
		if json.Unmarshal(e.body, &inner) != nil {
			return
		}
		fields, name, ok := envelopeFields(inner["event"])
		if ok {
			e.inner, e.name, e.body = inner, name, fields["payload"]
		}
	}
}

func typeName(raw json.RawMessage) (string, bool) {
	var name string
	err := json.Unmarshal(raw, &name)
	return name, err == nil && name != ""
}

func envelopeFields(raw json.RawMessage) (map[string]json.RawMessage, string, bool) {
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(raw, &fields); err != nil {
		return nil, "", false
	}
	name, ok := typeName(fields["type"])
	return fields, name, ok && fields["payload"] != nil
}

// ? Native translations may also rename or suppress events; the clean adapter rewrites the body only.
func (e *wireEvent) translate(history *ControlHistory, revision uint32) (json.RawMessage, error) {
	body := e.body
	changed := false
	for _, change := range history.changes {
		if change.Name != e.name || change.At <= revision || change.At > history.current || change.Downgrade == nil {
			continue
		}
		next, err := change.Downgrade(bytes.Clone(body))
		if err != nil {
			return nil, err
		}
		if !json.Valid(next) {
			return nil, errors.New("event downgrade returned invalid JSON")
		}
		body, changed = next, true
	}
	if !changed {
		return e.encoded, nil
	}
	if e.inner == nil {
		return replaceEnvelopeField(e.outer, "payload", body)
	}
	fields, _, _ := envelopeFields(e.inner["event"])
	nested, err := replaceEnvelopeField(fields, "payload", body)
	if err != nil {
		return nil, err
	}
	payload, err := replaceEnvelopeField(e.inner, "event", nested)
	if err != nil {
		return nil, err
	}
	return replaceEnvelopeField(e.outer, "payload", payload)
}

func replaceEnvelopeField(fields map[string]json.RawMessage, name string, body json.RawMessage) (json.RawMessage, error) {
	copy := make(map[string]json.RawMessage, len(fields))
	for k, v := range fields {
		copy[k] = v
	}
	copy[name] = body
	return json.Marshal(copy)
}

func (s *Server) RequestName(method string, payload json.RawMessage) string {
	if method != "block.method" || s.sessions == nil {
		return method
	}
	input, err := decodeBlockMethodInput(payload)
	if err != nil {
		return method
	}
	sess, ok := s.sessions.Lookup(input.SessionID)
	if !ok {
		return method
	}
	block, ok := sess.Block(input.BlockID)
	if !ok {
		return method
	}
	return block.CreatorName() + "." + input.Method
}
