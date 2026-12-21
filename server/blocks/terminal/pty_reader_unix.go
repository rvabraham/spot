//go:build darwin || freebsd || linux

package terminal

import (
	"errors"
	"os"
	"sync"
	"syscall"
	"time"
)

type PTYReader struct {
	file   *os.File
	owned  bool
	mu     sync.Mutex
	parked bool
}

func NewPTYReader(file *os.File) *PTYReader {
	r := &PTYReader{file: file}
	conn, err := file.SyscallConn()
	if err != nil {
		return r
	}
	fd := -1
	if err := conn.Control(func(raw uintptr) {
		syscall.ForkLock.RLock()
		defer syscall.ForkLock.RUnlock()
		dup, err := syscall.Dup(int(raw))
		if err == nil {
			syscall.CloseOnExec(dup)
			if syscall.SetNonblock(dup, true) == nil {
				fd = dup
			} else {
				_ = syscall.Close(dup)
			}
		}
	}); err != nil || fd < 0 {
		return r
	}
	r.file = os.NewFile(uintptr(fd), file.Name())
	_ = file.Close()
	r.owned = true
	return r
}

func (r *PTYReader) Park() {
	if r == nil || !r.owned {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.file.SetReadDeadline(time.Now()) == nil {
		r.parked = true
	}
}

func (r *PTYReader) Read(p []byte) (int, error) {
	for {
		r.mu.Lock()
		parked := r.parked
		if parked {
			_ = r.file.SetReadDeadline(time.Time{})
		}
		r.mu.Unlock()
		buffer := p
		if parked && len(p) > 1 {
			buffer = p[:1]
		}
		n, err := r.file.Read(buffer)
		if errors.Is(err, os.ErrDeadlineExceeded) {
			continue
		}
		if parked && n != 0 {
			r.mu.Lock()
			r.parked = false
			_ = r.file.SetReadDeadline(time.Time{})
			r.mu.Unlock()
		}
		return n, err
	}
}

func (r *PTYReader) Close() {
	if r != nil {
		_ = r.file.Close()
	}
}

func (r *PTYReader) File() *os.File { return r.file }
