package http

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"sync"
	"sync/atomic"
	"time"

	"github.com/coder/websocket"
	"github.com/rvabraham/spot/server/internal/session"
)

// ? This standalone excerpt uses the underlying byte representation of data.RejectReason.
type rejectReason uint8

const dataHandshakeTimeout = 5 * time.Second

type dataRejectError struct {
	reason rejectReason
	cause  error
}

// arm64: 0x100f9eba0, 0x100f9ec30.
func (e *dataRejectError) Error() string {
	return fmt.Sprintf("data handshake rejected (%d): %v", e.reason, e.cause)
}

func (e *dataRejectError) Unwrap() error { return e.cause }

type dataHandshake struct {
	token  [16]byte
	offset uint64
	resume bool
}

func readDataHandshake(ctx context.Context, conn *websocket.Conn) (dataHandshake, error) {
	ctx, cancel := context.WithTimeout(ctx, dataHandshakeTimeout)
	defer cancel()
	read := func() (websocket.MessageType, []byte, error) { return conn.Read(ctx) }
	kind, hello, err := read()
	if err != nil {
		return dataHandshake{}, err
	}
	if kind == websocket.MessageBinary {
		switch {
		case len(hello) == 17 && hello[0] == 1:
			return dataHandshake{token: [16]byte(hello[1:])}, nil
		case len(hello) == 25 && hello[0] == 2:
			return dataHandshake{token: [16]byte(hello[1:]), offset: binary.LittleEndian.Uint64(hello[17:]), resume: true}, nil
		}
	}
	return dataHandshake{}, errors.New("invalid data handshake")
}

func rejectDataHandshake(ctx context.Context, conn *websocket.Conn, reason rejectReason, cause error) error {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	err := conn.Write(ctx, websocket.MessageBinary, []byte{0x82, byte(reason)})
	return errors.Join(&dataRejectError{reason: reason, cause: cause}, err, conn.Close(websocket.StatusPolicyViolation, cause.Error()))
}

type dataSocket struct{ conn *websocket.Conn }

func (s *dataSocket) close() { _ = s.conn.CloseNow() }

func (s *dataSocket) attachFailed() {
	_ = s.conn.Close(websocket.StatusProtocolError, "invalid data hello")
}

func (s *dataSocket) clientLeft(err error) bool {
	code := websocket.CloseStatus(err)
	return code == websocket.StatusNormalClosure || code == websocket.StatusGoingAway || errors.Is(err, context.Canceled)
}

// ? Clean transfers use a cancellable reader and do not retain input for resume.
func (*dataTickets) serveDataSocket(ctx context.Context, s *dataSocket, t dataTicket, nonce uint64) {
	reader := newDataWebSocketReader(ctx, s.conn)
	reader.keepReading = t.pluginStream
	defer func() { reader.CancelRead(nil) }()
	go reader.run()
	w := dataWebSocketWriter{ctx: ctx, conn: s.conn}
	pingCtx, stopPing := context.WithCancel(ctx)
	defer stopPing()
	pinger := heuristicPinger{peer: s.conn, writes: &w.writes, received: &reader.received}
	go func() {
		ticker := time.NewTicker(30 * time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-pingCtx.Done():
				return
			case <-ticker.C:
				probe, cancel := context.WithTimeout(pingCtx, 5*time.Second)
				err := pinger.Ping(probe)
				cancel()
				if err != nil {
					if pingCtx.Err() == nil {
						s.close()
					}
					return
				}
			}
		}
	}()
	stream := &dataStream{ctx: ctx, conn: s.conn, reader: reader, writer: &w, nonce: nonce}
	err := t.transfer(ctx, stream)
	if err == nil && !w.writeClosed.Load() {
		err = w.CloseWrite()
	}
	if !s.clientLeft(err) {
		closeDataStream(s.conn, err)
	}
}

func closeDataStream(conn *websocket.Conn, err error) {
	code, reason := dataCloseCode(err)
	_ = conn.Close(code, reason)
}

func dataCloseCode(err error) (websocket.StatusCode, string) {
	switch {
	case err == nil:
		return websocket.StatusNormalClosure, ""
	case errors.Is(err, session.ErrBlockNotFound):
		return websocket.StatusPolicyViolation, "unavailable block data"
	default:
		return websocket.StatusInternalError, "data transfer failed"
	}
}

func dataShouldLog(err error) bool {
	code := websocket.CloseStatus(err)
	return err != nil && !errors.Is(err, context.Canceled) && !errors.Is(err, io.EOF) &&
		code != websocket.StatusNormalClosure && code != websocket.StatusGoingAway
}

type dataWebSocketWriter struct {
	ctx         context.Context
	conn        *websocket.Conn
	writes      atomic.Uint64
	writeClosed atomic.Bool
}

func (s *dataWebSocketWriter) CloseWrite() error {
	if s.writeClosed.Swap(true) {
		return nil
	}
	return s.conn.Write(s.ctx, websocket.MessageBinary, nil)
}

type dataWebSocketReader struct {
	ctx         context.Context
	cancel      context.CancelCauseFunc
	conn        *websocket.Conn
	messages    chan []byte
	stopped     chan struct{}
	done        chan struct{}
	keepReading bool
	stopOnce    sync.Once
	cancelOnce  sync.Once
	err         error
	buffer      []byte
	received    atomic.Uint64
}

func newDataWebSocketReader(ctx context.Context, conn *websocket.Conn) *dataWebSocketReader {
	ctx, cancel := context.WithCancelCause(ctx)
	return &dataWebSocketReader{ctx: ctx, cancel: cancel, conn: conn, messages: make(chan []byte), stopped: make(chan struct{}), done: make(chan struct{})}
}

func (r *dataWebSocketReader) run() {
	defer close(r.done)
	r.stop(r.receive())
}

func (r *dataWebSocketReader) receive() error {
	ended := false
	for {
		kind, b, err := r.conn.Read(r.ctx)
		if err != nil {
			return err
		}
		if kind != websocket.MessageBinary {
			return errors.New("data frame must be binary")
		}
		if ended {
			return errors.New("data received after input end")
		}
		r.received.Add(1)
		if len(b) == 0 {
			if !r.keepReading {
				return io.EOF
			}
			ended = true
			r.stop(io.EOF)
			continue
		}
		select {
		case r.messages <- b:
		case <-r.ctx.Done():
			return context.Cause(r.ctx)
		}
	}
}

func (r *dataWebSocketReader) stop(err error) {
	r.stopOnce.Do(func() {
		r.err = err
		close(r.stopped)
	})
}

func (r *dataWebSocketReader) Read(p []byte) (int, error) {
	if len(p) == 0 {
		return 0, nil
	}
	if len(r.buffer) == 0 {
		select {
		case r.buffer = <-r.messages:
		case <-r.stopped:
			return 0, r.err
		case <-r.ctx.Done():
			return 0, context.Cause(r.ctx)
		}
	}
	n := copy(p, r.buffer)
	r.buffer = r.buffer[n:]
	return n, nil
}

func (r *dataWebSocketReader) CancelRead(cause error) { r.cancelOnce.Do(func() { r.cancel(cause) }) }

type heuristicPinger struct {
	peer               interface{ Ping(context.Context) error }
	writes, received   *atomic.Uint64
	seen, seenReceived uint64
	onPong             func()
}

func (p *heuristicPinger) Ping(ctx context.Context) error {
	writes, received := p.writes.Load(), p.received.Load()
	previousWrites, previousReceived := p.seen, p.seenReceived
	p.seen, p.seenReceived = writes, received
	if writes != previousWrites || received != previousReceived {
		return nil
	}
	if err := p.peer.Ping(ctx); err != nil {
		return err
	}
	if p.onPong != nil {
		p.onPong()
	}
	return nil
}
