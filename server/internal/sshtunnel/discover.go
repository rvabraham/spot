package sshtunnel

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
)

func FindSSH() (string, error) {
	if path, err := exec.LookPath("ssh"); err == nil {
		return path, nil
	}
	const fallback = "/usr/bin/ssh"
	if info, err := os.Stat(fallback); err == nil && !info.IsDir() {
		return fallback, nil
	}
	return "", &Error{Kind: NotInstalled, Detail: fmt.Sprintf("no ssh on PATH or at %s", fallback)}
}

func checkSSHPath(path string) error {
	info, err := os.Stat(path)
	switch {
	case err == nil && !info.IsDir():
		return nil
	case err == nil:
		return &Error{Kind: NotInstalled, Detail: fmt.Sprintf("%s is a directory", path)}
	case errors.Is(err, os.ErrNotExist):
		return &Error{Kind: NotInstalled, Detail: fmt.Sprintf("%s does not exist", path), Err: err}
	default:
		return &Error{Kind: NotInstalled, Detail: err.Error(), Err: err}
	}
}
