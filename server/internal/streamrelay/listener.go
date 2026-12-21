package streamrelay

import (
	"context"
	"errors"
	"net"
	"sync"
	"sync/atomic"
	"time"
)

type Listener struct {
	ln          net.Listener
	closeOnce   sync.Once
	closed      chan struct{}
	closeErr    error
	open        PeerOpenFunc
	openTimeout time.Duration
	slots       chan struct{}
	served      atomic.Bool
}

type OpenFunc func(context.Context) (Stream, error)
type PeerOpenFunc func(context.Context, net.Addr) (Stream, error)

func Listen(ctx context.Context, network, address string, open OpenFunc, limit int, timeout time.Duration) (*Listener, error) {
	if open == nil {
		return nil, errors.New("stream opener is required")
	}
	return ListenPeer(ctx, network, address, func(ctx context.Context, _ net.Addr) (Stream, error) {
		return open(ctx)
	}, limit, timeout)
}

func ListenPeer(ctx context.Context, network, address string, open PeerOpenFunc, limit int, timeout time.Duration) (*Listener, error) {
	if open == nil {
		return nil, errors.New("stream opener is required")
	}
	var ln net.Listener
	var err error
	if network == "unix" {
		ln, err = listenUnix(ctx, address)
	} else {
		var config net.ListenConfig
		ln, err = config.Listen(ctx, network, address)
	}
	if err != nil {
		return nil, err
	}
	return &Listener{ln: ln, open: open, slots: make(chan struct{}, max(1, limit)), closed: make(chan struct{}), openTimeout: timeout}, nil
}

// arm64: 0x10090e2f0.
func (l *Listener) Addr() net.Addr { return l.ln.Addr() }

// arm64: 0x10090e340 and 0x100910540.
func (l *Listener) Close() error {
	l.closeOnce.Do(func() {
		close(l.closed)
		l.closeErr = l.ln.Close()
	})
	return l.closeErr
}

func (l *Listener) Serve(ctx context.Context) error {
	if !l.served.CompareAndSwap(false, true) {
		return errors.New("relay listener already served")
	}
	ctx, cancel := context.WithCancel(ctx)
	stopServe := context.AfterFunc(ctx, func() { _ = l.Close() })
	var workers sync.WaitGroup
	defer workers.Wait()
	defer func() { stopServe(); cancel(); _ = l.Close() }()
	for {
		select {
		case l.slots <- struct{}{}:
		case <-ctx.Done():
			return ctx.Err()
		case <-l.closed:
			return nil
		}
		conn, err := l.ln.Accept()
		if err != nil {
			<-l.slots
			if errors.Is(err, net.ErrClosed) {
				return nil
			}
			return err
		}
		workers.Add(1)
		go func() {
			defer workers.Done()
			defer func() { <-l.slots }()
			defer conn.Close()
			l.handle(ctx, conn)
		}()
	}
}

func (l *Listener) handle(ctx context.Context, conn net.Conn) {
	openCtx := ctx
	if l.openTimeout > 0 {
		var cancel context.CancelFunc
		openCtx, cancel = context.WithTimeout(ctx, l.openTimeout)
		defer func() { cancel() }()
	}
	stream, err := l.open(openCtx, conn.RemoteAddr())
	if err != nil || openCtx.Err() != nil || stream == nil {
		if stream != nil {
			abortStream(stream)
		}
		resetConn(conn)
		return
	}
	_ = relay(ctx, conn, stream)
}
