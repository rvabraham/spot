package http

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"io"
	"net"
	"sync"
	"sync/atomic"
	"time"

	"github.com/rvabraham/spot/server/internal/session"
)

const pluginBytesProtocol = "rex.bytes.v1"
const pluginDataTimeout = 5 * time.Second

type pluginDataEndpoint struct {
	listener *net.UnixListener
	mu       sync.Mutex
	pending  map[[16]byte]chan *net.UnixConn
	done     chan struct{}
	next     atomic.Uint64
}

func listenPluginData(path string) (*pluginDataEndpoint, error) {
	ln, err := net.ListenUnix("unix", &net.UnixAddr{Name: path, Net: "unix"})
	if err != nil {
		return nil, err
	}
	d := &pluginDataEndpoint{listener: ln, pending: make(map[[16]byte]chan *net.UnixConn), done: make(chan struct{})}
	go d.accept()
	return d, nil
}

func (d *pluginDataEndpoint) accept() {
	defer close(d.done)
	limit := make(chan struct{}, 16)
	for {
		c, err := d.listener.AcceptUnix()
		if err != nil {
			return
		}
		select {
		case limit <- struct{}{}:
			go func() {
				defer func() { <-limit }()
				d.admit(c)
			}()
		default:
			c.Close()
		}
	}
}

func (d *pluginDataEndpoint) admit(c *net.UnixConn) {
	_ = c.SetReadDeadline(time.Now().Add(pluginDataTimeout))
	var hello [17]byte
	if _, err := io.ReadFull(c, hello[:]); err == nil && hello[0] == 1 {
		d.mu.Lock()
		if ch := d.pending[[16]byte(hello[1:])]; ch != nil {
			delete(d.pending, [16]byte(hello[1:]))
			_ = c.SetReadDeadline(time.Time{})
			ch <- c
			d.mu.Unlock()
			return
		}
		d.mu.Unlock()
	}
	c.Close()
}

func (d *pluginDataEndpoint) close() {
	_ = d.listener.Close()
	<-d.done
}

type pluginStreamKey struct{}

type pluginStreamRequest struct {
	client, protocol string
	nonce            uint64
}

func (b *pluginBlock) supportsData() bool {
	for _, creator := range b.plugin.creators {
		if creator.Name == b.record.CreatorName {
			return creator.DataStreams
		}
	}
	return false
}

func (b *pluginBlock) ServeBlockData(ctx context.Context, ref string, stream io.ReadWriter) error {
	req, _ := ctx.Value(pluginStreamKey{}).(pluginStreamRequest)
	p := b.plugin
	p.mu.Lock()
	proc, data, online := p.process, p.data, b.online && b.supportsData()
	p.mu.Unlock()
	if !online || proc == nil {
		return session.ErrBlockNotFound
	}
	if req.protocol == "" || req.protocol == BytesProtocol {
		req.protocol = pluginBytesProtocol
	}
	if req.nonce == 0 {
		var buf [8]byte
		_, _ = rand.Read(buf[:])
		req.nonce = binary.LittleEndian.Uint64(buf[:]) | 1
	}
	var token [16]byte
	if _, err := rand.Read(token[:]); err != nil {
		return err
	}
	incoming := make(chan *net.UnixConn, 1)
	data.mu.Lock()
	data.pending[token] = incoming
	data.mu.Unlock()
	defer func() {
		data.mu.Lock()
		delete(data.pending, token)
		select {
		case c := <-incoming:
			_ = c.Close()
		default:
		}
		data.mu.Unlock()
	}()
	id := data.next.Add(1)
	msg := pluginMessage{"type": "data.open", "block_id": b.record.BlockID, "stream_id": id, "ref": ref,
		"client_id": req.client, "nonce": req.nonce, "subprotocol": req.protocol, "token": base64.RawURLEncoding.EncodeToString(token[:])}
	if _, err := proc.request(ctx, pluginDataTimeout, msg); err != nil {
		return err
	}
	timer := time.NewTimer(pluginDataTimeout)
	defer timer.Stop()
	var conn *net.UnixConn
	select {
	case conn = <-incoming:
	case <-timer.C:
		return errors.New("plugin did not open the data stream")
	case <-ctx.Done():
		return ctx.Err()
	case <-data.done:
		return errors.New("plugin stopped")
	}
	defer conn.Close()
	stop := context.AfterFunc(ctx, func() { _ = conn.Close() })
	defer stop()
	done := make(chan struct{})
	defer close(done)
	go func() {
		select {
		case <-data.done:
			_ = conn.Close()
		case <-done:
		}
	}()
	go func() {
		count, err := io.Copy(conn, stream)
		_ = conn.CloseWrite()
		if err == nil {
			_ = proc.send(ctx, pluginMessage{"type": "data.input_end", "stream_id": id, "count": count})
		}
	}()
	_, err := io.Copy(stream, conn)
	return err
}
