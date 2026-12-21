//go:build !windows

package terminal

import (
	"os"
	"os/exec"
	"strings"
)

func defaultLoginShell() string { return os.Getenv("SHELL") }

func fallbackLoginShell() string { return "/bin/sh" }

func (o ShellOptions) shellCommand(shell string) ([]string, error) {
	argv := []string{shell}
	if o.Login != nil && *o.Login {
		argv = append(argv, "-l")
	}
	if o.Interactive {
		argv = append(argv, "-i")
	}
	if len(o.Command) == 0 {
		return append(argv, o.Args...), nil
	}
	return append(append(argv, "-c", `exec "$@"`, shell), o.Command...), nil
}

func ResolveExecutable(name string) (string, error) {
	if strings.ContainsRune(name, '/') {
		return name, nil
	}
	return exec.LookPath(name)
}
