package sshtunnel

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"
)

type Kind int

const (
	Other Kind = iota
	NotInstalled
	Authentication
	HostKey
	Forward
	Connect
	NoServer
	Timeout
	InUse
)

func (k Kind) String() string {
	names := [...]string{"other", "not installed", "authentication", "host key", "forward", "connect", "no server", "timeout", "in use"}
	if k < 0 || int(k) >= len(names) {
		return fmt.Sprintf("Kind(%d)", k)
	}
	return names[k]
}

type Error struct {
	Kind                Kind
	Destination, Detail string
	Stderr              []string
	Time                time.Time
	Err                 error
}

// ? The native headline formatting is not fully recovered.
func (e *Error) Error() string {
	if e.Detail == "" {
		return fmt.Sprintf("SSH %s on %s: %v", e.Kind, e.Destination, e.Err)
	}
	return fmt.Sprintf("SSH %s on %s: %s", e.Kind, e.Destination, e.Detail)
}

func (e *Error) Unwrap() error { return e.Err }

// ? The fixture uses kind-matched Error values instead of the native sentinel table.
func (e *Error) Is(target error) bool {
	other, ok := target.(*Error)
	return ok && other != nil && kindErrors[e.Kind] != nil && e.Kind == other.Kind
}

var kindErrors = initKindErrors()

func initKindErrors() map[Kind]error {
	kinds := make(map[Kind]error)
	for kind := Other; kind <= InUse; kind++ {
		kinds[kind] = errors.New(kind.String())
	}
	return kinds
}

func (e *Error) DroppedBeforeLogin() bool {
	host, ok := closedConnectionHost(e.Detail)
	return e.Kind == Connect && ok && host == "UNKNOWN"
}

func (e *Error) LoginTimedOut() bool {
	if e.Kind == Timeout || errors.Is(e.Err, context.DeadlineExceeded) || isLoginTimedOutLine(e.Detail) {
		return true
	}
	for _, line := range e.Stderr {
		if isLoginTimedOutLine(line) || line == "Connection timed out during banner exchange" {
			return true
		}
	}
	return false
}

func closedConnectionHost(line string) (string, bool) {
	endpoint, ok := strings.CutPrefix(line, "Connection closed by ")
	if !ok {
		return "", false
	}
	host, _, ok := strings.Cut(endpoint, " port ")
	return host, ok && host != ""
}

func classifyStderr(lines []string) (Kind, string) {
	kind, detail := matchPatterns(lines)
	if host, ok := closedConnectionHost(detail); ok && host == "UNKNOWN" {
		return classifyProxyClosed(lines, detail)
	}
	return kind, detail
}

// ? Prefer a concrete forward failure over the proxy's generic closure line.
func classifyProxyClosed(lines []string, closure string) (Kind, string) {
	for _, line := range lines {
		if isChannelFailure(line) {
			return Forward, line
		}
	}
	return Connect, closure
}

func isChannelFailure(line string) bool {
	return strings.HasPrefix(line, "channel ") && strings.Contains(line, ": open failed:")
}

var patterns = []struct {
	kind  Kind
	lines []string
}{
	{HostKey, []string{"Host key verification failed", "REMOTE HOST IDENTIFICATION HAS CHANGED", "host key is known for"}},
	{Authentication, []string{"Permission denied (", "Too many authentication failures"}},
	{Forward, []string{"administratively prohibited", "Could not request local forwarding", "cannot listen to", "unix_listener:", "Bad local forwarding specification"}},
	{Connect, []string{"Could not resolve hostname", "Connection refused", "Connection timed out", "Operation timed out", "No route to host", "Network is unreachable", "Connection closed by", "Connection reset by", "kex_exchange_identification", "not responding", "Broken pipe"}},
}

func isLoginTimedOutLine(line string) bool {
	endpoint, prefix := strings.CutPrefix(line, "Connection to ")
	endpoint, suffix := strings.CutSuffix(endpoint, " timed out")
	host, port, found := strings.Cut(endpoint, " port ")
	return prefix && suffix && found && host != "" && port != "" && strings.IndexFunc(port, func(r rune) bool {
		return r < '0' || r > '9'
	}) == -1
}

// ? The proxy-closed classification is not included in this path.
func matchPatterns(lines []string) (Kind, string) {
	for _, group := range patterns {
		for i := len(lines) - 1; i >= 0; i-- {
			for _, needle := range group.lines {
				if strings.Contains(lines[i], needle) {
					return group.kind, lines[i]
				}
			}
		}
	}
	return Other, ""
}
