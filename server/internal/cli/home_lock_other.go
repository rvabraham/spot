//go:build !darwin && !dragonfly && !freebsd && !linux && !netbsd && !openbsd

package cli

import (
	"errors"
	"os"
)

func lockHomeHosts(string) (*os.File, error) {
	return nil, errors.New("home host caching is not supported on this platform")
}
