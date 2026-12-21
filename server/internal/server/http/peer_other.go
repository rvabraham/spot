//go:build !linux && (!darwin || !cgo)

package http

import "net"

func unixPeer(net.Conn) (int, int, int, bool) { return 0, 0, 0, false }
