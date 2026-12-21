//go:build unix

package kittymedium

import (
	"fmt"
	"runtime/debug"
	"syscall"

	"github.com/rvabraham/spot/server/blocks/terminal/internal/kittyapc"
)

func readSharedMemory(name string, t kittyapc.Transmission, opt Options) ([]byte, error) {
	if !validSharedMemoryName(name) {
		return nil, errInvalid
	}
	f, err := openSharedMemory(name)
	if err != nil {
		return nil, err
	}
	defer f.close()
	defer unlinkSharedMemory(name)
	data, err := readSharedMemoryRange(f, t, opt)
	if err != nil {
		return nil, err
	}
	return checkFileHeader(t, data, opt.MaxBytes)
}

func readSharedMemoryRange(f file, t kittyapc.Transmission, opt Options) ([]byte, error) {
	info, err := f.stat()
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, errInvalid
	}
	offset, count, err := sharedMemoryRange(t.Control, info.Size(), opt.MaxBytes)
	if err != nil {
		return nil, err
	}
	return copyMapped(f, offset, count)
}

func copyMapped(f file, offset, count int64) (data []byte, err error) {
	page := int64(syscall.Getpagesize())
	start := offset / page * page
	delta := offset - start
	mapping, err := syscall.Mmap(int(f.Fd()), start, int(count+delta), syscall.PROT_READ, syscall.MAP_SHARED)
	if err != nil {
		return nil, err
	}
	defer syscall.Munmap(mapping)
	old := debug.SetPanicOnFault(true)
	defer func() {
		debug.SetPanicOnFault(old)
		if fault := recover(); fault != nil {
			data, err = nil, fmt.Errorf("reading shared memory: %v", fault)
		}
	}()
	return append([]byte(nil), mapping[delta:]...), nil
}

var errUnsupported = syscall.ENOSYS
