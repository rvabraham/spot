//go:build !windows

package streamrelay

import (
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"time"
)

var socketReservations struct {
	sync.Mutex
	paths map[string]struct{}
}

func init() { socketReservations.paths = make(map[string]struct{}) }

func checkUnixPath(path string) error {
	if !filepath.IsAbs(path) || strings.ContainsRune(path, 0) {
		return fmt.Errorf("invalid Unix socket path %q", path)
	}
	if len(path) >= len(syscall.RawSockaddrUnix{}.Path) {
		return fmt.Errorf("Unix socket path too long: %q", path)
	}
	return nil
}

func reserveSocket(path string) error {
	socketReservations.Lock()
	defer socketReservations.Unlock()
	if _, exists := socketReservations.paths[path]; exists {
		return syscall.EADDRINUSE
	}
	socketReservations.paths[path] = struct{}{}
	return nil
}

func releaseSocket(path string) {
	socketReservations.Lock()
	defer socketReservations.Unlock()
	delete(socketReservations.paths, path)
}

type reservedListener struct {
	*net.UnixListener
	path   string
	socket os.FileInfo
	state  *reservationClose
}

type reservationClose struct {
	once sync.Once
	err  error
}

func (l reservedListener) Addr() net.Addr { return l.UnixListener.Addr() }

func (l reservedListener) Accept() (net.Conn, error) { return l.UnixListener.Accept() }

func (l *reservedListener) Close() error {
	l.state.once.Do(func() {
		l.state.err = l.UnixListener.Close()
		l.state.err = errors.Join(l.state.err, removeSameSocket(l.path, l.socket))
		releaseSocket(l.path)
	})
	return l.state.err
}

// ? A process-local reservation serializes stale-socket cleanup and bind.
func listenUnix(ctx context.Context, path string) (net.Listener, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if err := checkUnixPath(path); err != nil {
		return nil, err
	}
	dir, err := filepath.EvalSymlinks(filepath.Dir(path))
	if err != nil {
		return nil, err
	}
	key := filepath.Join(dir, filepath.Base(path))
	if err := reserveSocket(key); err != nil {
		return nil, err
	}
	keep := false
	defer func() {
		if !keep {
			releaseSocket(key)
		}
	}()
	if err := removeStaleSocket(ctx, key); err != nil {
		return nil, err
	}
	var config net.ListenConfig
	bound, err := config.Listen(ctx, "unix", key)
	if err != nil {
		return nil, err
	}
	ln := bound.(*net.UnixListener)
	info, err := os.Lstat(key)
	if err != nil {
		ln.SetUnlinkOnClose(false)
		_ = ln.Close()
		return nil, err
	}
	ln.SetUnlinkOnClose(false)
	keep = true
	return &reservedListener{UnixListener: ln, path: key, socket: info, state: &reservationClose{}}, nil
}

func removeStaleSocket(ctx context.Context, path string) error {
	info, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if info.Mode()&os.ModeSocket == 0 {
		return fmt.Errorf("not a Unix socket: %q", path)
	}
	dialer := net.Dialer{Timeout: 100 * time.Millisecond}
	conn, err := dialer.DialContext(ctx, "unix", path)
	if err == nil {
		_ = conn.Close()
		return syscall.EADDRINUSE
	}
	if !errors.Is(err, syscall.ECONNREFUSED) {
		return err
	}
	return removeSameSocket(path, info)
}

func removeSameSocket(path string, expected os.FileInfo) error {
	info, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if info.Mode()&os.ModeSocket != 0 && os.SameFile(info, expected) {
		return os.Remove(path)
	}
	return nil
}
