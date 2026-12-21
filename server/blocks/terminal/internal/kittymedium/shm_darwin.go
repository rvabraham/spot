//go:build cgo

package kittymedium

/*
#include <fcntl.h>
#include <stdlib.h>
#include <sys/mman.h>
static int open_shm_readonly(const char *name) {
	return shm_open(name, O_RDONLY, 0);
}
*/
import "C"

import (
	"os"
	"unsafe"
)

func openSharedMemory(name string) (file, error) {
	cname := C.CString(name)
	defer C.free(unsafe.Pointer(cname))
	fd, err := C.open_shm_readonly(cname)
	if fd < 0 {
		return file{}, err
	}
	return file{os.NewFile(uintptr(fd), name)}, nil
}

func unlinkSharedMemory(name string) {
	cname := C.CString(name)
	defer C.free(unsafe.Pointer(cname))
	C.shm_unlink(cname)
}
