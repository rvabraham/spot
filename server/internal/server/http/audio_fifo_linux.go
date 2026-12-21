package http

import (
	"os"
	"syscall"
)

func openAudioFIFO(path string) (*os.File, error) {
	return os.OpenFile(path, os.O_RDWR|syscall.O_NONBLOCK, 0600)
}
