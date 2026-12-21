package sshtunnel

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"net"
	"path/filepath"
	"strings"
	"time"
)

func (s Spec) key() string {
	sum := sha256.Sum256([]byte(s.Destination + "\x00" + s.RemoteSocket))
	return hex.EncodeToString(sum[:8])
}

type Spec struct {
	Destination   string
	RemoteSocket  string
	RuntimeDir    string
	Options       []string
	Prompt        Prompt
	WatchLogin    func() LoginWatcher
	SSHPath       string
	ReadyTimeout  time.Duration
	MinRetryDelay time.Duration
	MaxRetryDelay time.Duration
}

func (s Spec) normalized() (Spec, error) {
	if s.Destination == "" || strings.HasPrefix(s.Destination, "-") || strings.ContainsAny(s.Destination, "\x00\r\n\t ") {
		return Spec{}, errors.New("invalid SSH destination")
	}
	if !filepath.IsAbs(s.RemoteSocket) || strings.ContainsAny(s.RemoteSocket, ":\x00\r\n") {
		return Spec{}, errors.New("remote socket must be an absolute socket path without colons")
	}
	if s.SSHPath == "" {
		path, err := FindSSH()
		if err != nil {
			return Spec{}, err
		}
		s.SSHPath = path
	}
	if s.ReadyTimeout <= 0 {
		s.ReadyTimeout = 15 * time.Second
	}
	if s.MinRetryDelay <= 0 {
		s.MinRetryDelay = 250 * time.Millisecond
	}
	if s.MaxRetryDelay <= 0 {
		s.MaxRetryDelay = 10 * time.Second
	}
	if s.MaxRetryDelay < s.MinRetryDelay {
		s.MaxRetryDelay = s.MinRetryDelay
	}
	return s, nil
}

func (s Spec) args(addr *net.UnixAddr) []string {
	args := append([]string{"-N", "-T", "-o", "ExitOnForwardFailure=yes"}, loginArgs(s.Prompt)...)
	args = append(args, keepaliveArgs()...)
	for _, option := range s.Options {
		args = append(args, "-o", option)
	}
	return append(args, "-L", addr.Name+":"+s.RemoteSocket, "--", s.Destination)
}

// ? The fixture receives the already-created per-instance directory.
func (s Spec) LocalAddr(dir string) (*net.UnixAddr, error) { return localAddr(dir) }

func keepaliveArgs() []string {
	return []string{"-o", "ServerAliveInterval=10", "-o", "ServerAliveCountMax=3"}
}
