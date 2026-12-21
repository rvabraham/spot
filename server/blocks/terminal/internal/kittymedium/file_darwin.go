package kittymedium

import (
	"bytes"
	"syscall"
	"unsafe"
)

func (f file) canonicalPath() (string, error) {
	var path [1024]byte
	_, _, err := syscall.Syscall(syscall.SYS_FCNTL, f.Fd(), syscall.F_GETPATH, uintptr(unsafe.Pointer(&path[0])))
	if err != 0 {
		return "", err
	}
	return string(bytes.TrimRight(path[:], "\x00")), nil
}
