//go:build !linux

package http

import (
	"errors"
	"os"
)

func openAudioFIFO(string) (*os.File, error) {
	return nil, errors.New("audio FIFOs are unavailable")
}
