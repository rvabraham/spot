//go:build darwin && cgo

package http

/*
#include <unistd.h>
#include <sys/socket.h>
#include <sys/un.h>

static int rex_unix_peer(int fd, uid_t *uid, gid_t *gid, pid_t *pid) {
	socklen_t len = sizeof(*pid);
	return getpeereid(fd, uid, gid) || getsockopt(fd, SOL_LOCAL, LOCAL_PEERPID, pid, &len);
}
*/
import "C"

import "net"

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
		var u C.uid_t
		var g C.gid_t
		var p C.pid_t
		if C.rex_unix_peer(C.int(fd), &u, &g, &p) == 0 {
			uid, gid, pid, ok = int(u), int(g), int(p), true
		}
	})
	return uid, gid, pid, ok && err == nil
}
