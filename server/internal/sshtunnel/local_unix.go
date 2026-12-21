//go:build unix

package sshtunnel

import (
	"errors"
	"net"
	"os"
	"path/filepath"
)

// ? The fixture owns an ephemeral directory instead of a persistent process lock.
type localEndpoint struct {
	addr *net.UnixAddr
	dir  string
}

func openLocal(spec Spec) (*localEndpoint, error) {
	dir, err := privateDir(spec.RuntimeDir, "rexssh-"+spec.key()+"-")
	if err != nil {
		return nil, err
	}
	addr, err := spec.LocalAddr(dir)
	if err != nil {
		_ = os.Remove(dir)
		return nil, err
	}
	return &localEndpoint{addr: addr, dir: dir}, nil
}

func localAddr(dir string) (*net.UnixAddr, error) {
	path, err := socketPath(dir)
	if err != nil {
		return nil, err
	}
	return &net.UnixAddr{Name: path, Net: "unix"}, nil
}

func socketPath(dir string) (string, error) {
	path := filepath.Join(dir, "ssh.sock")
	if len(path) > unixSocketPathLimit {
		return "", errors.New("SSH socket path is too long")
	}
	return path, nil
}

var unixSocketPathLimit int

func init() { unixSocketPathLimit = 103 }

func privateDir(root, prefix string) (string, error) { return os.MkdirTemp(root, prefix) }

func (l *localEndpoint) close() { _ = os.RemoveAll(l.dir) }
