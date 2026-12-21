package sshtunnel

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

type RemoteError struct {
	Destination string
	ExitCode    int
	Stderr      []string
}

// arm64: 0x100fafaa0.
func (e *RemoteError) Error() string {
	if len(e.Stderr) == 0 {
		return fmt.Sprintf("command on %s exited with status %d", e.Destination, e.ExitCode)
	}
	return fmt.Sprintf("command on %s failed: %s", e.Destination, e.Stderr[len(e.Stderr)-1])
}

type Command struct {
	Destination  string
	Args         []string
	SSHPath      string
	Options      []string
	Prompt       Prompt
	Share        *Share
	LoginWatcher LoginWatcher
}

func (c Command) normalized() (Command, error) {
	if c.Destination == "" || strings.HasPrefix(c.Destination, "-") || strings.ContainsAny(c.Destination, "\x00\r\n\t ") {
		return Command{}, errors.New("invalid SSH destination")
	}
	if len(c.Args) == 0 {
		return Command{}, errors.New("remote command required")
	}
	if c.SSHPath == "" {
		path, err := FindSSH()
		if err != nil {
			return Command{}, err
		}
		c.SSHPath = path
	} else if err := checkSSHPath(c.SSHPath); err != nil {
		return Command{}, err
	}
	return c, nil
}

func (c Command) args() []string {
	args := append([]string{"-T"}, loginArgs(c.Prompt)...)
	for _, option := range c.Options {
		args = append(args, "-o", option)
	}
	quoted := make([]string, len(c.Args))
	for i, arg := range c.Args {
		quoted[i] = QuoteArg(arg)
	}
	return append(args, "--", c.Destination, strings.Join(quoted, " "))
}

func QuoteArg(arg string) string { return "'" + strings.ReplaceAll(arg, "'", "'\"'\"'") + "'" }

func (c Command) Output(ctx context.Context, stdin io.Reader, stderr io.Writer) ([]byte, error) {
	var out firstWriter
	watch := startLoginWatch(c.LoginWatcher)
	out.first = func() { watch.end(nil) }
	if err := c.run(ctx, stdin, &out, stderr, watch); err != nil {
		return nil, err
	}
	return out.buf.Bytes(), nil
}

type firstWriter struct {
	buf   bytes.Buffer
	first func()
}

func (w *firstWriter) Write(p []byte) (int, error) {
	if len(p) > 0 && w.first != nil {
		w.first()
		w.first = nil
	}
	return w.buf.Write(p)
}

func (c Command) failure(err error, stderr string) error {
	var exit *exec.ExitError
	if !errors.As(err, &exit) {
		return err
	}
	var lines []string
	if message := strings.TrimSpace(stderr); message != "" {
		lines = strings.Split(message, "\n")
	}
	return &RemoteError{Destination: c.Destination, ExitCode: exit.ExitCode(), Stderr: lines}
}

// ? Use pollable local pipes for deadlines; Spot also tracks its SSH lease.
func (c Command) Dial(ctx context.Context) (_ net.Conn, err error) {
	watch := startLoginWatch(c.LoginWatcher)
	defer func() {
		if err != nil {
			watch.end(err)
		}
	}()
	c, err = c.normalized()
	if err != nil {
		return nil, err
	}
	c, release, err := c.acquireShare(ctx)
	if err != nil {
		return nil, err
	}
	defer func() {
		if err != nil {
			release()
		}
	}()
	reader, childOut, err := os.Pipe()
	if err != nil {
		return nil, err
	}
	defer childOut.Close()
	childIn, writer, err := os.Pipe()
	if err != nil {
		reader.Close()
		return nil, err
	}
	defer childIn.Close()
	childCtx, cancel := context.WithCancel(ctx)
	cmd := exec.CommandContext(childCtx, c.SSHPath, c.args()...)
	setPromptEnvironment(cmd, c.Prompt)
	stderr := lineWriter{lines: &ring{lines: make([]string, 0, 32)}, watch: watch}
	cmd.Stdin, cmd.Stdout, cmd.Stderr = childIn, childOut, &stderr
	cmd.WaitDelay = time.Second
	if err := startProcess(cmd); err != nil {
		cancel()
		reader.Close()
		writer.Close()
		return nil, err
	}
	conn := &commandConn{r: reader, w: writer, destination: c.Destination, cancel: cancel, exited: make(chan struct{}), shared: c.Share != nil}
	go func() {
		err := cmd.Wait()
		lines := conn.readStderr(&stderr)
		if err != nil {
			if childCtx.Err() != nil {
				conn.exitErr = childCtx.Err()
			} else {
				conn.exitErr = c.failure(err, lines)
			}
		}
		close(conn.exited)
		release()
		watch.end(conn.exitErr)
	}()
	return conn, nil
}

type commandConn struct {
	r, w        *os.File
	destination string
	cancel      context.CancelFunc
	closeOnce   sync.Once
	exited      chan struct{}
	exitErr     error
	received    atomic.Bool
	shared      bool
}

// ? os/exec reads stderr; this finalizes the buffered diagnostic stream.
func (c *commandConn) readStderr(stderr *lineWriter) string {
	stderr.flush()
	return strings.Join(stderr.lines.snapshot(), "\n")
}

func (c *commandConn) failure() error {
	<-c.exited
	return c.exitErr
}

// ? The fixture treats first output as evidence that a shared command started.
func (c *commandConn) LoggedIn() bool { return !c.shared || c.received.Load() }

func (c *commandConn) Read(p []byte) (int, error) {
	n, err := c.r.Read(p)
	if n > 0 {
		c.received.Store(true)
	}
	if errors.Is(err, io.EOF) {
		if failure := c.failure(); failure != nil {
			err = failure
		}
	}
	return n, err
}
func (c *commandConn) Write(p []byte) (int, error) { return c.w.Write(p) }
func (c *commandConn) CloseWrite() error           { return c.w.Close() }
func (c *commandConn) Close() error {
	c.closeOnce.Do(func() { c.cancel(); _ = c.r.Close(); _ = c.w.Close(); <-c.exited })
	return nil
}
func (c *commandConn) SetReadDeadline(t time.Time) error  { return c.r.SetReadDeadline(t) }
func (c *commandConn) SetWriteDeadline(t time.Time) error { return c.w.SetWriteDeadline(t) }
func (c *commandConn) SetDeadline(t time.Time) error {
	return errors.Join(c.SetReadDeadline(t), c.SetWriteDeadline(t))
}
func (c *commandConn) LocalAddr() net.Addr  { return commandAddr("local") }
func (c *commandConn) RemoteAddr() net.Addr { return commandAddr(c.destination) }

type commandAddr string

func (a commandAddr) Network() string { return "ssh" }
func (a commandAddr) String() string  { return string(a) }
