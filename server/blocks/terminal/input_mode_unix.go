//go:build darwin || freebsd || linux

package terminal

import (
	"os"
	"runtime"
	"syscall"
	"unsafe"
)

func InputMode(f *os.File) (any, error) {
	var mode syscall.Termios
	var errno syscall.Errno
	c, err := f.SyscallConn()
	if err != nil {
		return nil, err
	}
	err = c.Control(func(fd uintptr) {
		_, _, errno = syscall.Syscall(syscall.SYS_IOCTL, fd, terminalGetAttributes, uintptr(unsafe.Pointer(&mode)))
	})
	runtime.KeepAlive(f)
	if err != nil {
		return nil, err
	}
	if errno != 0 {
		return nil, errno
	}
	return InputModeResp{Echo: mode.Lflag&syscall.ECHO != 0, Canonical: mode.Lflag&syscall.ICANON != 0, Signals: mode.Lflag&syscall.ISIG != 0}, nil
}

func ForegroundGroup(f *os.File) int {
	var group int32
	c, err := f.SyscallConn()
	if err != nil {
		return 0
	}
	if err := c.Control(func(fd uintptr) {
		if _, _, errno := syscall.Syscall(syscall.SYS_IOCTL, fd, syscall.TIOCGPGRP, uintptr(unsafe.Pointer(&group))); errno != 0 {
			group = 0
		}
	}); err != nil {
		return 0
	}
	return int(group)
}
