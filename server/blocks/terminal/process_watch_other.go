//go:build !darwin && !windows

package terminal

import (
	"context"
	"errors"
	"os"
	"syscall"
	"time"
)

func WatchProcessExit(ctx context.Context, pid int, exited func()) {
	if pid <= 0 {
		return
	}
	proc, err := os.FindProcess(pid)
	if err != nil {
		if ctx.Err() == nil && errors.Is(err, os.ErrProcessDone) {
			exited()
		}
		return
	}
	go func() {
		defer proc.Release()
		ticker := time.NewTicker(250 * time.Millisecond)
		defer ticker.Stop()
		for ctx.Err() == nil {
			err := proc.Signal(syscall.Signal(0))
			if errors.Is(err, os.ErrProcessDone) || errors.Is(err, syscall.ESRCH) {
				if ctx.Err() == nil {
					exited()
				}
				return
			}
			select {
			case <-ctx.Done():
			case <-ticker.C:
			}
		}
	}()
}
