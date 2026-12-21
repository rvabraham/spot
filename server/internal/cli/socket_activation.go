package cli

import (
	"fmt"
	"net"
	"os"
	"runtime"
	"strconv"
)

func inheritedUnixListener(socket string) (*net.UnixListener, error) {
	if runtime.GOOS != "linux" || os.Getenv("LISTEN_PID") != strconv.Itoa(os.Getpid()) {
		return nil, nil
	}
	count := os.Getenv("LISTEN_FDS")
	name := os.Getenv("LISTEN_FDNAMES")
	for _, key := range []string{"LISTEN_PID", "LISTEN_FDS", "LISTEN_FDNAMES"} {
		_ = os.Unsetenv(key)
	}
	if count == "0" {
		return nil, nil
	}
	if count != "1" {
		return nil, fmt.Errorf("systemd passed %q listeners; expected one Unix socket", count)
	}
	file := os.NewFile(3, name)
	defer file.Close()
	listener, err := net.FileListener(file)
	if err != nil {
		return nil, fmt.Errorf("read systemd listener: %w", err)
	}
	unix, ok := listener.(*net.UnixListener)
	if !ok || unix.Addr().String() != socket {
		_ = listener.Close()
		return nil, fmt.Errorf("systemd passed socket %s (%q) but the server listens on %s", listener.Addr(), name, socket)
	}
	return unix, nil
}

func notifySystemdReady() error {
	socket := os.Getenv("NOTIFY_SOCKET")
	if runtime.GOOS != "linux" || socket == "" {
		return nil
	}
	_ = os.Unsetenv("NOTIFY_SOCKET")
	conn, err := net.DialUnix("unixgram", nil, &net.UnixAddr{Name: socket, Net: "unixgram"})
	if err != nil {
		return fmt.Errorf("notify systemd: %w", err)
	}
	defer conn.Close()
	_, err = conn.Write([]byte("READY=1"))
	return err
}
