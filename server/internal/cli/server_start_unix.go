//go:build unix

package cli

import (
	"errors"
	"os"
	"os/exec"
	"syscall"
)

func detachFixtureServer(cmd *exec.Cmd) error {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	return nil
}

func openDetachedServerLog(path string) (*os.File, error) {
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_APPEND|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0600)
	if err != nil {
		return nil, err
	}
	info, err := f.Stat()
	if err == nil && (!info.Mode().IsRegular() || info.Mode().Perm()&0077 != 0) {
		err = errors.New("expected a private regular server log")
	}
	if err != nil {
		_ = f.Close()
		return nil, err
	}
	return f, nil
}
