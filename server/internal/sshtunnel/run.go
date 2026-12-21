package sshtunnel

import (
	"context"
	"io"
	"os/exec"
	"strings"
	"sync"
)

// ? The clean runner streams stdout and retains a bounded tail of stderr.
func (c Command) Run(ctx context.Context, stdin io.Reader, stdout, stderr io.Writer) (err error) {
	return c.run(ctx, stdin, stdout, stderr, startLoginWatch(c.LoginWatcher))
}

func (c Command) run(ctx context.Context, stdin io.Reader, stdout, stderr io.Writer, watch *loginWatch) (err error) {
	defer func() { watch.end(err) }()
	c, err = c.normalized()
	if err != nil {
		return err
	}
	c, release, err := c.acquireShare(ctx)
	if err != nil {
		return err
	}
	defer release()
	cmd := exec.CommandContext(ctx, c.SSHPath, c.args()...)
	setPromptEnvironment(cmd, c.Prompt)
	diagnostic := lineWriter{lines: &ring{lines: make([]string, 0, 32)}, watch: watch}
	cmd.Stdin, cmd.Stdout, cmd.Stderr = stdin, stdout, &diagnostic
	if stderr != nil {
		cmd.Stderr = io.MultiWriter(&diagnostic, stderr)
	}
	err = cmd.Run()
	diagnostic.flush()
	if err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return c.failure(err, strings.Join(diagnostic.lines.snapshot(), "\n"))
	}
	return nil
}

type lineWriter struct {
	mu      sync.Mutex
	lines   *ring
	partial []byte
	watch   *loginWatch
}

func (w *lineWriter) Write(data []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	for _, b := range data {
		if b == '\n' {
			w.endLine()
			continue
		}
		if len(w.partial) < 4096 {
			w.partial = append(w.partial, b)
		}
	}
	return len(data), nil
}

func (w *lineWriter) flush() {
	w.mu.Lock()
	defer w.mu.Unlock()
	if len(w.partial) != 0 {
		w.endLine()
	}
}

func (w *lineWriter) endLine() {
	if line := strings.TrimSpace(string(w.partial)); line != "" {
		w.lines.add(line)
		w.watch.line(line)
	}
	w.partial = w.partial[:0]
}
