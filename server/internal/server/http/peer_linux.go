package http

import (
	"net"
	"syscall"
)

func unixPeer(conn net.Conn) (uid, gid, pid int, ok bool) {
	socket, valid := conn.(*net.UnixConn)
	if !valid {
		return
	}
	raw, err := socket.SyscallConn()
	if err != nil {
		return
	}
	err = raw.Control(func(fd uintptr) {
		p, err := syscall.GetsockoptUcred(int(fd), syscall.SOL_SOCKET, syscall.SO_PEERCRED)
		if err == nil {
			uid, gid, pid, ok = int(p.Uid), int(p.Gid), int(p.Pid), true
		}
	})
	return uid, gid, pid, ok && err == nil
}
