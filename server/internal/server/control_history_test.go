package server

import (
	"bytes"
	"encoding/json"
	"testing"
)

func TestWireEventDowngrade(t *testing.T) {
	var calls int
	s := NewConfig(Config{Revision: 31, EventChanges: []EventChange{{
		Name: "block_created", At: 31, Downgrade: func(body json.RawMessage) (json.RawMessage, error) {
			calls++
			return bytes.ReplaceAll(body, []byte("block_id"), []byte("id")), nil
		},
	}}})
	t.Cleanup(func() { _ = s.Close() })
	current := json.RawMessage(`{"type":"session_event","payload":{"session_id":"s","event":{"type":"block_created","payload":{"block_id":"b"}}}}`)
	event := s.encodeEvent(current)
	for range 2 {
		payload, err := event.payloadAt(s.ControlHistory(), 30)
		if err != nil || !bytes.Contains(payload, []byte(`"session_id":"s"`)) ||
			!bytes.Contains(payload, []byte(`"id":"b"`)) || bytes.Contains(payload, []byte(`"block_id"`)) {
			t.Fatalf("revision 30 payload = %s, %v", payload, err)
		}
	}
	if payload, err := event.payloadAt(s.ControlHistory(), 31); err != nil || !bytes.Equal(payload, current) || calls != 1 {
		t.Fatalf("revision 31 payload = %s, %v; rewrites = %d", payload, err, calls)
	}
}
