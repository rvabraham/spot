package localendpoint

import (
	"fmt"
	"net"
	"os"
	"runtime"
	"strconv"
)

func (e Endpoint) ActivatedListener() (net.Listener, error) {
	if runtime.GOOS != "linux" || os.Getenv("LISTEN_PID") != strconv.Itoa(os.Getpid()) {
		return nil, nil
	}
	count := os.Getenv("LISTEN_FDS")
	for _, key := range []string{"LISTEN_PID", "LISTEN_FDS", "LISTEN_FDNAMES"} {
		_ = os.Unsetenv(key)
	}
	if count != "1" {
		return nil, fmt.Errorf("expected one socket from systemd, got %q", count)
	}
	fd := os.NewFile(3, "systemd listener")
	defer fd.Close()
	ln, err := net.FileListener(fd)
	if err != nil {
		return nil, err
	}
	if addr := ln.Addr(); addr.Network() != e.Network || addr.String() != e.Address {
		_ = ln.Close()
		return nil, fmt.Errorf("systemd socket %s does not match %s", addr, e)
	}
	return ln, nil
}

func NotifyReady() error {
	if runtime.GOOS != "linux" {
		return nil
	}
	addr := os.Getenv("NOTIFY_SOCKET")
	if addr == "" {
		return nil
	}
	_ = os.Unsetenv("NOTIFY_SOCKET")
	conn, err := net.DialUnix("unixgram", nil, &net.UnixAddr{Name: addr, Net: "unixgram"})
	if err != nil {
		return err
	}
	defer conn.Close()
	_, err = conn.Write([]byte("READY=1"))
	return err
}
