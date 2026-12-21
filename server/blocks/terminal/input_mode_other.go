//go:build !darwin && !freebsd && !linux

package terminal

import (
	"errors"
	"os"
)

func InputMode(*os.File) (any, error) {
	return nil, errors.New("not_supported: terminal input mode unavailable")
}

func ForegroundGroup(*os.File) int { return 0 }
