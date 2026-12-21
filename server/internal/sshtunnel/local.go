package sshtunnel

import (
	"net"
	"os"
)

type localEndpoint struct {
	addr *net.UnixAddr
	dir  string
}

func (l *localEndpoint) close() { _ = os.RemoveAll(l.dir) }
