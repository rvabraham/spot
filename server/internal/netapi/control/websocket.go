package control

import (
	"context"
	"unicode/utf8"

	"github.com/coder/websocket"
)

type ProtocolError struct {
	message string
	status  websocket.StatusCode
	reason  string
}

func (e *ProtocolError) Error() string { return e.message }

func (e *ProtocolError) WebSocketCloseStatus() websocket.StatusCode {
	if e.status == 0 {
		return websocket.StatusProtocolError
	}
	return e.status
}

func (e *ProtocolError) WebSocketCloseReason() string {
	if e.reason != "" {
		return e.reason
	}
	return "protocol error"
}

func InvalidHello() error {
	return &ProtocolError{message: "invalid hello", reason: "invalid hello"}
}

type StoppingError struct{}

func (*StoppingError) Error() string                              { return "server is stopping" }
func (*StoppingError) WebSocketCloseReason() string               { return "server is stopping" }
func (*StoppingError) WebSocketCloseStatus() websocket.StatusCode { return websocket.StatusGoingAway }

type RefusedError struct {
	Reason string
}

func (e *RefusedError) Error() string { return "refusing control client: " + e.Reason }

func (e *RefusedError) WebSocketCloseStatus() websocket.StatusCode {
	return websocket.StatusPolicyViolation
}

func (e *RefusedError) WebSocketCloseReason() string {
	const maxReason = 123
	reason := e.Reason
	if len(reason) <= maxReason {
		return reason
	}
	reason = reason[:maxReason]
	for len(reason) > 0 && !utf8.ValidString(reason) {
		reason = reason[:len(reason)-1]
	}
	return reason
}

func ReadText(ctx context.Context, conn *websocket.Conn) ([]byte, error) {
	kind, text, err := conn.Read(ctx)
	if err != nil {
		return nil, err
	}
	if kind != websocket.MessageText {
		return nil, &ProtocolError{message: "control accepts only text messages", status: websocket.StatusUnsupportedData}
	}
	if !utf8.Valid(text) {
		return nil, &ProtocolError{message: "control text message is not valid UTF-8", status: websocket.StatusInvalidFramePayloadData}
	}
	return text, nil
}

func TruncateMethod(method string) string {
	const maxMethod = 128
	if len(method) <= maxMethod {
		return method
	}
	end := maxMethod
	for end > 0 && !utf8.RuneStart(method[end]) {
		end--
	}
	return method[:end] + "..."
}
