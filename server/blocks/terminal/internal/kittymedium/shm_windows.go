package kittymedium

import (
	"syscall"

	"github.com/rvabraham/spot/server/blocks/terminal/internal/kittyapc"
)

func readSharedMemory(name string, _ kittyapc.Transmission, _ Options) ([]byte, error) {
	if !validSharedMemoryName(name) {
		return nil, errInvalid
	}
	return nil, syscall.ENOSYS
}
