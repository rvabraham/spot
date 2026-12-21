package terminal

import (
	"context"
	"errors"

	"golang.org/x/sys/windows"
)

func WatchProcessExit(ctx context.Context, pid int, exited func()) {
	if pid <= 0 || ctx.Err() != nil {
		return
	}
	process, err := windows.OpenProcess(windows.SYNCHRONIZE, false, uint32(pid))
	if err != nil {
		if errors.Is(err, windows.ERROR_INVALID_PARAMETER) && ctx.Err() == nil {
			exited()
		}
		return
	}
	go func() {
		defer windows.CloseHandle(process)
		for ctx.Err() == nil {
			event, err := windows.WaitForSingleObject(process, 250)
			if event == windows.WAIT_OBJECT_0 && err == nil {
				if ctx.Err() == nil {
					exited()
				}
				return
			}
			if err != nil || event != uint32(windows.WAIT_TIMEOUT) {
				return
			}
		}
	}()
}
