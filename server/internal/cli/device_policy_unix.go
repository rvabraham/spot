//go:build linux || darwin

package cli

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"syscall"
)

func readPolicyFile(path string) ([]byte, error) {
	info, err := os.Lstat(path)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, errors.New("the device policy must be a regular file, not a symbolic link")
	}
	dir, err := os.Lstat(filepath.Dir(path))
	if err != nil {
		return nil, err
	}
	if !dir.IsDir() || !trustedPolicyMode(dir) {
		return nil, errors.New("the device policy directory must be owned by root and writable only by root")
	}
	fd, err := syscall.Open(path, syscall.O_RDONLY|syscall.O_CLOEXEC|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil, fmt.Errorf("opening device policy: %w", err)
	}
	file := os.NewFile(uintptr(fd), path)
	defer file.Close()
	info, err = file.Stat()
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() || !trustedPolicyMode(info) {
		return nil, errors.New("the device policy file must be owned by root and writable only by root")
	}
	const maxBytes = 1 << 20
	raw, err := io.ReadAll(io.LimitReader(file, maxBytes+1))
	if len(raw) > maxBytes {
		return nil, errors.New("device policy is too large")
	}
	return raw, err
}

func trustedPolicyMode(info os.FileInfo) bool {
	stat, ok := info.Sys().(*syscall.Stat_t)
	return ok && stat.Uid == 0 && info.Mode().Perm()&0022 == 0
}
