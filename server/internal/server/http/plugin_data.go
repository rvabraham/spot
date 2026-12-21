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

	"github.com/coder/websocket"
	"github.com/rvabraham/spot/server/internal/session"
	"github.com/rvabraham/spot/server/sdk/apitypes"
)

const pluginBytesProtocol = "rex.bytes.v1"
const pluginDataTimeout = 5 * time.Second

type pluginDataEndpoint struct {
	listener *net.UnixListener
	mu       sync.Mutex
	pending  map[[16]byte]chan *net.UnixConn
	streams  map[uint64]*pluginDataStream
	done     chan struct{}
	next     atomic.Uint64
}

func listenPluginData(path string) (*pluginDataEndpoint, error) {
	ln, err := net.ListenUnix("unix", &net.UnixAddr{Name: path, Net: "unix"})
	if err != nil {
		return nil, err
	}
	d := &pluginDataEndpoint{listener: ln, pending: make(map[[16]byte]chan *net.UnixConn), streams: make(map[uint64]*pluginDataStream), done: make(chan struct{})}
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

type pluginDataStream struct {
	block     apitypes.BlockID
	outputEnd chan uint64
}

func (d *pluginDataEndpoint) receive(msg pluginReply) {
	if msg.Type != "data.output_end" {
		return
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	if stream := d.streams[msg.StreamID]; stream != nil && stream.block == msg.BlockID {
		select {
		case stream.outputEnd <- msg.Count:
		default:
		}
	}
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
	id := data.next.Add(1)
	state := &pluginDataStream{block: b.record.BlockID, outputEnd: make(chan uint64, 1)}
	data.mu.Lock()
	data.pending[token] = incoming
	data.streams[id] = state
	data.mu.Unlock()
	defer func() {
		data.mu.Lock()
		delete(data.pending, token)
		delete(data.streams, id)
		select {
		case c := <-incoming:
			_ = c.Close()
		default:
		}
		data.mu.Unlock()
	}()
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
	wire, _ := stream.(interface {
		finishPluginOutput() error
		pluginPeerDone() <-chan struct{}
	})
	var peerDone <-chan struct{}
	if wire != nil {
		peerDone = wire.pluginPeerDone()
	}
	input := make(chan bool, 1)
	go func() {
		count, err := io.Copy(conn, stream)
		lost := err != nil
		msg := pluginMessage{"type": "data.input_end", "block_id": state.block, "stream_id": id, "count": count}
		if lost {
			msg["lost"] = true
		}
		if !lost || websocket.CloseStatus(err) == -1 {
			_ = proc.send(ctx, msg)
		}
		_ = conn.CloseWrite()
		input <- lost
	}()
	type chunk struct {
		data []byte
		err  error
	}
	output := make(chan chunk)
	go func() {
		for {
			buf := make([]byte, maxDataFrame)
			n, err := conn.Read(buf)
			select {
			case output <- chunk{buf[:n], err}:
			case <-done:
				return
			}
			if err != nil {
				return
			}
		}
	}()
	cancelPeer := func() error {
		_ = proc.send(ctx, pluginMessage{"type": "data.cancel", "block_id": state.block, "stream_id": id, "cause": "client_closed"})
		return context.Canceled
	}
	var delivered uint64
	var target *uint64
	var outputDone bool
	for {
		if target != nil && delivered >= *target && !outputDone {
			outputDone = true
			if wire == nil {
				return nil
			}
			if err := wire.finishPluginOutput(); err != nil {
				return err
			}
			output = nil
		}
		select {
		case lost := <-input:
			input = nil
			if lost {
				return cancelPeer()
			}
		case <-peerDone:
			peerDone = nil
			if input == nil {
				return cancelPeer()
			}
		case count := <-state.outputEnd:
			target = &count
		case c := <-output:
			n, err := stream.Write(c.data)
			if err != nil {
				return err
			}
			delivered += uint64(n)
			if c.err != nil {
				if errors.Is(c.err, io.EOF) {
					return nil
				}
				return c.err
			}
		case <-ctx.Done():
			return ctx.Err()
		case <-data.done:
			return errors.New("plugin stopped")
		}
		if peerDone == nil && wire != nil && input == nil {
			return cancelPeer()
		}
	}
}
