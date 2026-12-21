package control

import (
	"strings"
	"testing"

	"github.com/coder/websocket"
)

func TestControlCloseErrors(t *testing.T) {
	protocol := &ProtocolError{message: "diagnostic"}
	if protocol.Error() != "diagnostic" || protocol.WebSocketCloseStatus() != websocket.StatusProtocolError ||
		protocol.WebSocketCloseReason() != "protocol error" {
		t.Fatal(protocol)
	}
	reason := strings.Repeat("a", 122)
	refusal := &RefusedError{Reason: reason + "世"}
	if refusal.Error() != "refusing control client: "+refusal.Reason ||
		refusal.WebSocketCloseStatus() != websocket.StatusPolicyViolation || refusal.WebSocketCloseReason() != reason {
		t.Fatal(refusal)
	}
}

func TestTruncateMethod(t *testing.T) {
	prefix := strings.Repeat("a", 127)
	if got := TruncateMethod(prefix + "世"); got != prefix+"..." {
		t.Fatal(got)
	}
	if got := TruncateMethod(prefix + "b"); got != prefix+"b" {
		t.Fatal(got)
	}
}
