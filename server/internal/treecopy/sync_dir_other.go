//go:build !windows

package treecopy

import (
	"errors"
	"os"
	"syscall"
)

func syncDirectory(file *os.File) error {
	err := file.Sync()
	if errors.Is(err, syscall.EINVAL) || errors.Is(err, syscall.ENOTSUP) {
		return nil
	}
	return osError(err)
}
