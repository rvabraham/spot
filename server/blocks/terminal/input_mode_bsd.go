//go:build darwin || freebsd

package terminal

import "syscall"

const terminalGetAttributes = syscall.TIOCGETA
