package control

import (
	"bufio"
	"context"
	"io"
	"net"
	"net/http"
	"sync"
	"sync/atomic"
	"time"

	"github.com/coder/websocket"
)

type Traffic struct {
	w             meteredWriter
	receivedBytes atomic.Uint64
	gate          *pingGate
}

func Accept(w http.ResponseWriter, r *http.Request, options *websocket.AcceptOptions) (*websocket.Conn, *Traffic, error) {
	traffic := &Traffic{gate: &pingGate{wake: make(chan struct{})}}
	traffic.w.gate = traffic.gate
	conn, err := websocket.Accept(meteredResponseWriter{w, traffic}, r, options)
	if err != nil {
		return nil, nil, err
	}
	return conn, traffic, nil
}

type meteredResponseWriter struct {
	http.ResponseWriter
	traffic *Traffic
}

func (w meteredResponseWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }
func (w meteredResponseWriter) Header() http.Header         { return w.ResponseWriter.Header() }
func (w meteredResponseWriter) Write(p []byte) (int, error) { return w.ResponseWriter.Write(p) }
func (w meteredResponseWriter) WriteHeader(status int)      { w.ResponseWriter.WriteHeader(status) }

func (w meteredResponseWriter) Hijack() (net.Conn, *bufio.ReadWriter, error) {
	conn, buffer, err := http.NewResponseController(w.Unwrap()).Hijack()
	if err != nil {
		return nil, nil, err
	}
	if err := buffer.Writer.Flush(); err != nil {
		_ = conn.Close()
		return nil, nil, err
	}
	w.traffic.w.conn = conn
	buffer.Writer.Reset(&w.traffic.w)
	return meteredConn{conn, &w.traffic.receivedBytes}, buffer, nil
}

type meteredWriter struct {
	conn net.Conn
	sent atomic.Uint64
	gate *pingGate
}

func (w *meteredWriter) Write(p []byte) (int, error) {
	if w.gate != nil && len(p) > 0 && p[0] == 0x89 {
		w.gate.pingWritten()
	}
	const chunk = 8192
	total := 0
	for len(p) > 0 {
		part := p[:min(len(p), chunk)]
		n, err := w.conn.Write(part)
		w.sent.Add(uint64(n))
		total += n
		if err != nil {
			return total, err
		}
		if n != len(part) {
			return total, io.ErrShortWrite
		}
		p = p[n:]
	}
	return total, nil
}

type pingGate struct {
	mu                        sync.Mutex
	wake                      chan struct{}
	writing, pinging, pending bool
}

func (g *pingGate) changed() {
	close(g.wake)
	g.wake = make(chan struct{})
}

func (g *pingGate) startMessage(ctx context.Context) bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	for g.pending || g.writing {
		wake := g.wake
		g.mu.Unlock()
		select {
		case <-ctx.Done():
		case <-wake:
		}
		g.mu.Lock()
		if ctx.Err() != nil {
			return false
		}
	}
	if ctx.Err() != nil {
		return false
	}
	g.writing = true
	return true
}

func (g *pingGate) finishMessage() {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.writing = false
	g.changed()
}

func (g *pingGate) lockPing(ctx context.Context) bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	for g.pinging {
		wake := g.wake
		g.mu.Unlock()
		select {
		case <-ctx.Done():
		case <-wake:
		}
		g.mu.Lock()
		if ctx.Err() != nil {
			return false
		}
	}
	if ctx.Err() != nil {
		return false
	}
	g.pinging, g.pending = true, true
	return true
}

func (g *pingGate) pingWritten() {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.pending {
		g.pending = false
		g.changed()
	}
}

func (g *pingGate) unlockPing() {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.pinging, g.pending = false, false
	g.changed()
}

type meteredConn struct {
	net.Conn
	received *atomic.Uint64
}

func (c meteredConn) Close() error                       { return c.Conn.Close() }
func (c meteredConn) LocalAddr() net.Addr                { return c.Conn.LocalAddr() }
func (c meteredConn) RemoteAddr() net.Addr               { return c.Conn.RemoteAddr() }
func (c meteredConn) SetDeadline(t time.Time) error      { return c.Conn.SetDeadline(t) }
func (c meteredConn) SetReadDeadline(t time.Time) error  { return c.Conn.SetReadDeadline(t) }
func (c meteredConn) SetWriteDeadline(t time.Time) error { return c.Conn.SetWriteDeadline(t) }
func (c meteredConn) Write(p []byte) (int, error)        { return c.Conn.Write(p) }

func (c meteredConn) Read(p []byte) (int, error) {
	n, err := c.Conn.Read(p)
	c.received.Add(uint64(n))
	return n, err
}
