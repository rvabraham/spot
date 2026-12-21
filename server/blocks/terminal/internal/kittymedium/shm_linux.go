package kittymedium

import "os"

func openSharedMemory(name string) (file, error) { return openFile("/dev/shm" + name) }

func unlinkSharedMemory(name string) { _ = os.Remove("/dev/shm" + name) }
