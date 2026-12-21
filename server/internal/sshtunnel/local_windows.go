package sshtunnel

import (
	"errors"
	"fmt"
	"net"
)

func openLocal(Spec) (*localEndpoint, error) {
	return nil, fmt.Errorf("SSH Unix socket forwarding: %w", errors.ErrUnsupported)
}

func localAddr(string) (*net.UnixAddr, error) {
	return nil, fmt.Errorf("SSH Unix socket forwarding: %w", errors.ErrUnsupported)
}

func openShareDir(string) (string, error) {
	return "", fmt.Errorf("OpenSSH connection sharing: %w", errors.ErrUnsupported)
}
