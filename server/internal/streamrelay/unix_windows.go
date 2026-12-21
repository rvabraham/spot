package streamrelay

import (
	"context"
	"net"
)

func listenUnix(ctx context.Context, path string) (net.Listener, error) {
	return nil, unsupportedError{}
}
