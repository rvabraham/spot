//go:build unix

package kittymedium

import (
	"os"
	"syscall"
)

func openFile(path string) (file, error) {
	fd, err := syscall.Open(path, syscall.O_RDONLY|syscall.O_CLOEXEC|syscall.O_NONBLOCK|syscall.O_NOFOLLOW, 0)
	if err != nil {
		return file{}, err
	}
	return file{os.NewFile(uintptr(fd), path)}, nil
}
