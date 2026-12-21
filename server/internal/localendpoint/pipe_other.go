//go:build !windows

package localendpoint

import (
	"context"
	"errors"
	"net"
)

func Default(string) (Endpoint, error) { return Endpoint{}, errors.ErrUnsupported }

func dialPipe(context.Context, string) (net.Conn, error) { return nil, errors.ErrUnsupported }

func listenPipe(string) (net.Listener, error) { return nil, errors.ErrUnsupported }

func PipePeer(net.Conn) (sid string, pid int, ok bool) { return "", 0, false }
