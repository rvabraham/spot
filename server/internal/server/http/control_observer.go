package http

import (
	"context"
	"encoding/json"
	"errors"
	"log"
	"time"

	"github.com/rvabraham/spot/server/internal/netapi/control"
)

// ? The clean logger records method, IDs, timing and outcome, not raw payloads.
func (h Control) controlObserver(request ControlMessage, start time.Time, err error) {
	if h.log == nil {
		return
	}
	session, window, block := controlPayloadIDs(request.Payload)
	kind := ""
	if request.Method == "block.event" {
		kind = controlBlockEventType(request.Payload)
	}
	if errors.Is(err, context.Canceled) {
		logControlRequestCanceled(h.log, control.TruncateMethod(request.Method), start)
		return
	}
	logControlRequestComplete(h.log, control.TruncateMethod(request.Method), kind, session, window, block, start, err)
}

func controlPayloadIDs(raw json.RawMessage) (session, window, block string) {
	var fields map[string]json.RawMessage
	if json.Unmarshal(raw, &fields) != nil {
		return "", "", ""
	}
	return jsonStringValue(fields["session_id"]), jsonStringValue(fields["window_id"]), jsonStringValue(fields["block_id"])
}

func jsonStringValue(raw json.RawMessage) string {
	var value string
	if json.Unmarshal(raw, &value) != nil {
		return ""
	}
	return value
}

func controlBlockEventType(raw json.RawMessage) string {
	var payload struct {
		Event struct {
			Type string `json:"type"`
		} `json:"event"`
	}
	if json.Unmarshal(raw, &payload) != nil {
		return ""
	}
	return payload.Event.Type
}

func logControlRequestComplete(l *log.Logger, method, kind, session, window, block string, start time.Time, err error) {
	l.Printf("control request method=%q event=%q session=%q window=%q block=%q duration=%s status=%d", method, kind, session, window, block, time.Since(start), statusForError(err))
}

func logControlRequestCanceled(l *log.Logger, method string, start time.Time) {
	l.Printf("control request canceled method=%q duration=%s", method, time.Since(start))
}

func logControlDrop(l *log.Logger, err error) {
	if l != nil && dataShouldLog(err) {
		l.Printf("control connection dropped: %v", err)
	}
}
