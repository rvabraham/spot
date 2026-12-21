package sshtunnel

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"
)

// ? A fixture share uses one OpenSSH master rather than the native slot pool.
type Share struct {
	base   Command
	dir    string
	path   string
	idle   time.Duration
	mu     sync.Mutex
	users  int
	closed bool
	master *sharedMaster
}

type sharedMaster struct {
	cancel context.CancelFunc
	done   chan struct{}
	err    error
	timer  *time.Timer
}

type shareLease struct {
	share *Share
	once  sync.Once
}

func NewShare(base Command, runtimeDir string, idle time.Duration) (*Share, error) {
	if runtimeDir == "" {
		runtimeDir = "/tmp"
	}
	base.Args = []string{":"}
	base.Share = nil
	base, err := base.normalized()
	if err != nil {
		return nil, err
	}
	dir, err := openShareDir(runtimeDir)
	if err != nil {
		return nil, err
	}
	path := filepath.Join(dir, "master")
	if err := checkControlDir(path); err != nil {
		_ = os.Remove(dir)
		return nil, err
	}
	if idle <= 0 {
		idle = 30 * time.Second
	}
	base.Options = slices.Clone(base.Options)
	return &Share{base: base, dir: dir, path: path, idle: idle}, nil
}

func checkControlDir(path string) error {
	if len(path) > 80 || strings.ContainsAny(path, "%$") {
		return errors.New("invalid OpenSSH master socket path")
	}
	return nil
}

func (s *Share) Joinable(c Command) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.joinable(c)
}

func (s *Share) joinable(c Command) bool {
	return !s.closed && c.Destination == s.base.Destination &&
		c.SSHPath == s.base.SSHPath && slices.Equal(c.Options, s.base.Options)
}

func (s *Share) Close() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.closed = true
	s.stopMaster()
	_ = os.Remove(s.dir)
}

func (s *Share) stopMaster() {
	if m := s.master; m != nil {
		if m.timer != nil {
			m.timer.Stop()
		}
		m.cancel()
		<-m.done
		_ = os.Remove(s.path)
		s.master = nil
	}
}

func (s *Share) join(ctx context.Context, c Command) (Command, func(), error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return c, nil, errors.New("SSH share is closed")
	}
	if !s.joinable(c) {
		return c, nil, errors.New("SSH command does not match share configuration")
	}
	if m := s.master; m != nil {
		select {
		case <-m.done:
			s.stopMaster()
		default:
		}
	}
	if s.master == nil {
		if err := s.startMaster(ctx); err != nil {
			return c, nil, err
		}
	}
	m := s.master
	if m.timer != nil {
		m.timer.Stop()
		m.timer = nil
	}
	s.users++
	lease := &shareLease{share: s}
	c.Prompt = NoPrompt{}
	c.Options = lease.options(c.Options)
	return c, lease.release, nil
}

func (l *shareLease) options(options []string) []string {
	return append([]string{"ControlMaster=no", "ControlPath=" + l.share.path}, options...)
}

func (l *shareLease) release() {
	l.once.Do(func() {
		s := l.share
		s.mu.Lock()
		defer s.mu.Unlock()
		s.users--
		if s.users == 0 && s.master != nil {
			current := s.master
			var timer *time.Timer
			timer = time.AfterFunc(s.idle, func() {
				s.mu.Lock()
				defer s.mu.Unlock()
				if s.users == 0 && s.master == current && current.timer == timer {
					s.stopMaster()
				}
			})
			current.timer = timer
		}
	})
}

func (s *Share) startMaster(ctx context.Context) error {
	ctx, timeout := context.WithTimeout(ctx, 15*time.Second)
	defer timeout()
	masterCtx, cancel := context.WithCancel(context.Background())
	m := &sharedMaster{cancel: cancel, done: make(chan struct{})}
	args := append([]string{"-M", "-N", "-T", "-o", "ControlPath=" + s.path, "-o", "ControlPersist=no"}, loginArgs(s.base.Prompt)...)
	for _, option := range s.base.Options {
		args = append(args, "-o", option)
	}
	args = append(args, "--", s.base.Destination)
	cmd := exec.CommandContext(masterCtx, s.base.SSHPath, args...)
	cmd.WaitDelay = time.Second
	setPromptEnvironment(cmd, s.base.Prompt)
	if err := startProcess(cmd); err != nil {
		cancel()
		return err
	}
	s.master = m
	go func() {
		m.err = cmd.Wait()
		close(m.done)
	}()
	return s.awaitMaster(ctx, m)
}

func (s *Share) awaitMaster(ctx context.Context, m *sharedMaster) error {
	poll := time.NewTicker(25 * time.Millisecond)
	defer poll.Stop()
	for {
		select {
		case <-m.done:
			s.stopMaster()
			if m.err != nil {
				return m.err
			}
			return errors.New("SSH master exited before login")
		case <-ctx.Done():
			s.stopMaster()
			return ctx.Err()
		case <-poll.C:
			if masterAnswers(ctx, s.base, s.path) {
				return nil
			}
		}
	}
}

func masterAnswers(ctx context.Context, base Command, path string) bool {
	if info, err := os.Lstat(path); err != nil || info.Mode()&os.ModeSocket == 0 {
		return false
	}
	probeCtx, cancel := context.WithTimeout(ctx, time.Second)
	defer cancel()
	args := []string{"-S", path, "-O", "check"}
	for _, option := range base.Options {
		args = append(args, "-o", option)
	}
	return exec.CommandContext(probeCtx, base.SSHPath, append(args, "--", base.Destination)...).Run() == nil
}

func (c Command) acquireShare(ctx context.Context) (Command, func(), error) {
	if c.Share == nil {
		return c, func() {}, nil
	}
	return c.Share.join(ctx, c)
}
