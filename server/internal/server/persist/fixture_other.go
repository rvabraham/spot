//go:build !darwin && !dragonfly && !freebsd && !linux && !netbsd && !openbsd && !windows

package persist

import (
	"errors"
	"os"
)

func lockFixtureStore(string) (*os.File, error) {
	return nil, errors.New("fixture state locking is not supported on this platform")
}
