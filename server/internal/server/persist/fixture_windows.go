package persist

import (
	"fmt"
	"os"
	"path/filepath"

	"golang.org/x/sys/windows"
)

func lockFixtureStore(dir string) (*os.File, error) {
	lock, err := os.OpenFile(filepath.Join(dir, ".fixture-lock"), os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return nil, err
	}
	err = windows.LockFileEx(windows.Handle(lock.Fd()), windows.LOCKFILE_EXCLUSIVE_LOCK|windows.LOCKFILE_FAIL_IMMEDIATELY, 0, 1, 0, &windows.Overlapped{})
	if err != nil {
		_ = lock.Close()
		return nil, fmt.Errorf("lock fixture state: %w", err)
	}
	return lock, nil
}
