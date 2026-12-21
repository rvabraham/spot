package sshtunnel

import (
	"context"
	"errors"
	"testing"
)

func TestWindowsStreamLocalUnsupported(t *testing.T) {
	_, err := Open(context.Background(), Spec{Destination: "localhost", RemoteSocket: "/tmp/rex.sock", SSHPath: "ssh"})
	if !errors.Is(err, errors.ErrUnsupported) {
		t.Fatalf("unexpected Unix socket forwarding result: %v", err)
	}
}
