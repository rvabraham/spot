package terminal

import (
	"context"
	"errors"
	"syscall"

	"github.com/rvabraham/spot/server/blocks/terminal/internal/poller"
)

func WatchProcessExit(ctx context.Context, pid int, exited func()) {
	if ctx.Err() != nil || pid <= 0 {
		return
	}
	done := make(chan struct{})
	stop, err := poller.WatchProcess(pid, func() {
		close(done)
	})
	if err != nil {
		if errors.Is(err, syscall.ESRCH) && ctx.Err() == nil {
			exited()
		}
		return
	}
	go func() {
		defer stop()
		select {
		case <-ctx.Done():
		case <-done:
			if ctx.Err() == nil {
				exited()
			}
		}
	}()
}
