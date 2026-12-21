package streamrelay

import (
	"context"
	"errors"
	"io"
	"net"
	"sync"
)

type Stream interface {
	io.ReadWriteCloser
	CloseWrite() error
}

func relay(ctx context.Context, conn net.Conn, stream Stream) error {
	r := &relayer{conn: conn, stream: stream}
	defer r.close()
	stop := context.AfterFunc(ctx, func() { r.abort() })
	defer stop()
	finished := make(chan struct{})
	defer close(finished)
	if end, ok := stream.(interface{ Done() <-chan struct{} }); ok {
		go func() {
			select {
			case <-end.Done():
				if endError(stream) != nil {
					r.abort()
				}
			case <-finished:
			}
		}()
	}
	results := make(chan error, 2)
	var copies sync.WaitGroup
	copies.Add(2)
	defer copies.Wait()
	go func() {
		defer copies.Done()
		_, err := io.Copy(stream, conn)
		if err == nil {
			err = stream.CloseWrite()
		}
		results <- err
	}()
	go func() {
		defer copies.Done()
		_, err := io.Copy(conn, stream)
		if err == nil {
			if writer, ok := conn.(interface{ CloseWrite() error }); ok {
				err = writer.CloseWrite()
			} else {
				err = conn.Close()
			}
		}
		results <- err
	}()
	first := <-results
	if first != nil {
		r.abort()
	}
	second := <-results
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if first != nil {
		return first
	}
	if second != nil {
		return second
	}
	return endError(stream)
}

type relayer struct {
	conn   net.Conn
	stream Stream
	mu     sync.Mutex
	closed bool
}

func (r *relayer) close() {
	r.mu.Lock()
	defer r.mu.Unlock()
	if !r.closed {
		r.closed = true
		_ = r.conn.Close()
		_ = r.stream.Close()
	}
}

func (r *relayer) abort() {
	r.mu.Lock()
	defer r.mu.Unlock()
	if !r.closed {
		r.closed = true
		resetConn(r.conn)
		abortStream(r.stream)
	}
}

func resetConn(conn net.Conn) {
	if tcp, ok := conn.(*net.TCPConn); ok {
		_ = tcp.SetLinger(0)
	}
	_ = conn.Close()
}

func abortStream(stream Stream) {
	if aborter, ok := stream.(interface{ Abort() error }); ok {
		if aborter.Abort() == nil {
			return
		}
	}
	_ = stream.Close()
}

func endError(stream Stream) error {
	if end, ok := stream.(interface {
		Done() <-chan struct{}
		Err() error
	}); ok {
		select {
		case <-end.Done():
			if err := end.Err(); !errors.Is(err, io.EOF) {
				return err
			}
		default:
		}
	}
	return nil
}
