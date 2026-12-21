package streamrelay

import (
	"context"
	"net"
	"runtime"
)

type Dialer struct {
	network, target string
	dialer          net.Dialer
}

func NewDialer(network, target string) *Dialer { return &Dialer{network: network, target: target} }

func (d *Dialer) dial(ctx context.Context, streams ...Stream) (net.Conn, error) {
	if d.network == "unix" && runtime.GOOS == "windows" {
		return nil, unsupportedError{}
	}
	var stream Stream
	if len(streams) != 0 {
		stream = streams[0]
	}
	if end, ok := stream.(interface{ Done() <-chan struct{} }); ok {
		dialCtx, cancel := context.WithCancelCause(ctx)
		defer cancel(nil)
		finished := make(chan struct{})
		defer close(finished)
		go func() {
			select {
			case <-end.Done():
				cancel(endError(stream))
			case <-finished:
			}
		}()
		conn, err := d.dialer.DialContext(dialCtx, d.network, d.target)
		if err != nil && context.Cause(dialCtx) != nil {
			return nil, context.Cause(dialCtx)
		}
		return conn, err
	}
	return d.dialer.DialContext(ctx, d.network, d.target)
}

func (d *Dialer) Serve(ctx context.Context, stream Stream) error {
	conn, err := d.dial(ctx, stream)
	if err != nil {
		abortStream(stream)
		return err
	}
	return relay(ctx, conn, stream)
}
