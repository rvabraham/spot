package sshtunnel

import (
	"os/exec"
	"slices"
	"strings"
	"sync"
)

type Prompt interface{ isPrompt() }

type NoPrompt struct{}
type TerminalPrompt struct{}
type AskpassPrompt struct {
	Program string
	Env     []string
}

func (NoPrompt) isPrompt()       {}
func (TerminalPrompt) isPrompt() {}
func (AskpassPrompt) isPrompt()  {}

func loginArgs(p Prompt) []string {
	switch p.(type) {
	case TerminalPrompt, AskpassPrompt:
		return []string{"-o", "BatchMode=no"}
	default:
		return []string{"-o", "BatchMode=yes"}
	}
}

func setPromptEnvironment(cmd *exec.Cmd, p Prompt) {
	cmd.Env = environ(cmd.Environ(), p)
}

func environ(base []string, p Prompt) []string {
	if ask, ok := p.(AskpassPrompt); ok {
		env := slices.DeleteFunc(append(slices.Clone(base), ask.Env...), func(entry string) bool {
			name, _, _ := strings.Cut(entry, "=")
			return name == "SSH_ASKPASS" || name == "SSH_ASKPASS_REQUIRE"
		})
		return append(env, "SSH_ASKPASS="+ask.Program, "SSH_ASKPASS_REQUIRE=force")
	}
	return base
}

func startLoginWatch(w LoginWatcher) *loginWatch {
	if w == nil {
		return nil
	}
	return &loginWatch{w: w}
}

type LoginWatcher interface {
	End(error)
	Line(string)
}

type loginWatch struct {
	mu    sync.Mutex
	w     LoginWatcher
	ended bool
}

func (w *loginWatch) line(line string) {
	if w == nil {
		return
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	if !w.ended {
		w.w.Line(line)
	}
}

func (w *loginWatch) watching() bool {
	if w == nil {
		return false
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	return !w.ended
}

func (w *loginWatch) end(err error) {
	if w == nil {
		return
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	if !w.ended {
		w.ended = true
		w.w.End(err)
	}
}
