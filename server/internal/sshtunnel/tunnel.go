package sshtunnel

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"sync"
	"syscall"
	"time"
)

type State int

const (
	Starting State = iota
	Ready
	Reconnecting
	Closed
)

func (s State) String() string {
	switch s {
	case Starting:
		return "starting"
	case Ready:
		return "ready"
	case Reconnecting:
		return "reconnecting"
	case Closed:
		return "closed"
	default:
		return fmt.Sprintf("State(%d)", s)
	}
}

type Event struct {
	State State
	Err   error
	Time  time.Time
}

// ? Clean supervisor uses its own private socket and does not share OpenSSH leases.
type Tunnel struct {
	closeOnce     sync.Once
	forwardFailed chan struct{}
	forwardOnce   sync.Once
	addr          *net.UnixAddr
	cancel        context.CancelFunc
	done          chan struct{}
	events        chan Event
	mu            sync.Mutex
	state         State
	changed       chan struct{}
	readyTime     time.Time
	lastError     error
	stderr        ring
}

type startChild func(context.Context, Spec, *net.UnixAddr, *ring, *loginWatch) (<-chan error, error)

func Open(ctx context.Context, spec Spec) (*Tunnel, error) { return open(ctx, spec, nil) }

func open(ctx context.Context, spec Spec, start startChild) (*Tunnel, error) {
	spec, err := spec.normalized()
	if err != nil {
		return nil, err
	}
	local, err := openLocal(spec)
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithCancel(ctx)
	t := &Tunnel{addr: local.addr, cancel: cancel, done: make(chan struct{}), forwardFailed: make(chan struct{}),
		events: make(chan Event, 16), changed: make(chan struct{}), stderr: ring{lines: make([]string, 0, 32)}}
	if start == nil {
		start = t.startChild
	}
	t.events <- Event{State: Starting, Time: time.Now()}
	go t.supervise(ctx, spec, local, start)
	return t, nil
}

func (t *Tunnel) Addr() net.Addr                 { addr := *t.addr; return &addr }
func (t *Tunnel) Events() <-chan Event           { return t.events }
func (t *Tunnel) State() State                   { t.mu.Lock(); defer t.mu.Unlock(); return t.state }
func (t *Tunnel) ReadyTime() time.Time           { t.mu.Lock(); defer t.mu.Unlock(); return t.readyTime }
func (t *Tunnel) LastError() error               { t.mu.Lock(); defer t.mu.Unlock(); return t.lastError }
func (t *Tunnel) Stderr() []string               { return t.stderr.snapshot() }
func (t *Tunnel) Close()                         { t.closeOnce.Do(func() { t.stop() }) }
func (t *Tunnel) ForwardFailed() <-chan struct{} { return t.forwardFailed }

func (t *Tunnel) stop() {
	t.cancel()
	<-t.done
}

func (t *Tunnel) setLastError(err error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.lastError = err
	if errors.Is(err, &Error{Kind: Forward}) {
		t.forwardOnce.Do(func() { close(t.forwardFailed) })
	}
}

func (t *Tunnel) setState(state State, err error) {
	if err != nil {
		t.setLastError(err)
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	now := time.Now()
	if state == Ready {
		t.readyTime = now
	}
	t.state = state
	close(t.changed)
	t.changed = make(chan struct{})
	event := Event{State: state, Err: err, Time: now}
	select {
	case t.events <- event:
	default:
		select {
		case <-t.events:
		default:
		}
		t.events <- event
	}
}

func (t *Tunnel) Dial(ctx context.Context) (net.Conn, error) {
	for {
		t.mu.Lock()
		state, changed := t.state, t.changed
		t.mu.Unlock()
		if state == Closed {
			return nil, net.ErrClosed
		}
		if state == Ready {
			var d net.Dialer
			conn, err := d.DialContext(ctx, "unix", t.addr.Name)
			if err == nil {
				return conn, nil
			}
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-changed:
		}
	}
}

func (t *Tunnel) startChild(ctx context.Context, spec Spec, addr *net.UnixAddr, stderr *ring, watch *loginWatch) (<-chan error, error) {
	cmd := exec.CommandContext(ctx, spec.SSHPath, spec.args(addr)...)
	setPromptEnvironment(cmd, spec.Prompt)
	diagnostic := lineWriter{lines: &ring{lines: make([]string, 0, 32)}}
	history := lineWriter{lines: stderr, watch: watch}
	reader, writer, err := os.Pipe()
	if err != nil {
		return nil, err
	}
	defer writer.Close()
	cmd.Stderr = writer
	cmd.WaitDelay = time.Second
	cmd.Cancel = func() error { return signalProcess(cmd.Process, syscall.SIGKILL) }
	if err := startProcess(cmd); err != nil {
		_ = reader.Close()
		return nil, err
	}
	done := make(chan error, 1)
	stderrDone := make(chan struct{})
	go func() {
		t.readStderr(reader, &history, &diagnostic)
		close(stderrDone)
	}()
	go func() {
		err := cmd.Wait()
		select {
		case <-stderrDone:
		case <-time.After(cmd.WaitDelay):
			_ = reader.Close()
			<-stderrDone
		}
		if err != nil && ctx.Err() == nil {
			err = t.exitError(spec, err, diagnostic.lines.snapshot())
		}
		done <- err
		close(done)
	}()
	return done, nil
}

func (t *Tunnel) readStderr(reader *os.File, history, diagnostic *lineWriter) {
	defer reader.Close()
	defer func() {
		history.flush()
		diagnostic.flush()
	}()
	_, _ = io.Copy(io.MultiWriter(diagnostic, history), reader)
}

func (t *Tunnel) exitError(spec Spec, err error, lines []string) error {
	kind, detail := classifyStderr(lines)
	return &Error{Kind: kind, Destination: spec.Destination, Detail: detail, Stderr: lines, Time: time.Now(), Err: err}
}

func (t *Tunnel) supervise(ctx context.Context, spec Spec, local *localEndpoint, start startChild) {
	defer close(t.done)
	defer close(t.events)
	defer t.setState(Closed, nil)
	defer local.close()
	delay := spec.MinRetryDelay
	for ctx.Err() == nil {
		_ = os.Remove(t.addr.Name)
		child, cancel := context.WithCancel(ctx)
		var watch *loginWatch
		if spec.WatchLogin != nil {
			watch = startLoginWatch(spec.WatchLogin())
		}
		done, err := start(child, spec, t.addr, &t.stderr, watch)
		if err == nil {
			ready, exited, reason := t.awaitReady(child, done, spec.ReadyTimeout)
			err = reason
			if ready {
				watch.end(nil)
				t.setState(Ready, nil)
				delay = spec.MinRetryDelay
				select {
				case err = <-done:
					exited = true
				case <-ctx.Done():
				}
			}
			cancel()
			if !exited {
				<-done
			}
		} else {
			cancel()
		}
		if ctx.Err() != nil {
			err = ctx.Err()
		} else if err == nil {
			err = errors.New("SSH tunnel exited")
		}
		watch.end(err)
		if ctx.Err() != nil {
			return
		}
		t.setState(Reconnecting, err)
		timer := time.NewTimer(delay)
		select {
		case <-ctx.Done():
			timer.Stop()
			return
		case <-timer.C:
		}
		delay += min(delay, spec.MaxRetryDelay-delay)
	}
}

func (t *Tunnel) awaitReady(ctx context.Context, done <-chan error, timeout time.Duration) (ready, exited bool, err error) {
	return t.pollReady(ctx, done, timeout)
}

func (t *Tunnel) pollReady(ctx context.Context, done <-chan error, timeout time.Duration) (ready, exited bool, err error) {
	timer := time.NewTimer(timeout)
	defer timer.Stop()
	poll := time.NewTicker(15 * time.Millisecond)
	defer poll.Stop()
	for {
		select {
		case err := <-done:
			return false, true, err
		case <-ctx.Done():
			return false, false, ctx.Err()
		case <-timer.C:
			return false, false, context.DeadlineExceeded
		case <-poll.C:
			if fi, err := os.Stat(t.addr.Name); err == nil && fi.Mode()&os.ModeSocket != 0 {
				return true, false, nil
			}
		}
	}
}
