package http

import (
	"context"
	"crypto/rand"
	"encoding/binary"
	"errors"
	"io"
	"os"
	"time"

	"github.com/coder/websocket"
)

const downloadResumeGrace = 15 * time.Second
const maxResumableDownloads = 16

type resumableDownload struct {
	owner  string
	ctx    context.Context
	cancel context.CancelFunc
	file   *os.File
	nonce  [8]byte
	token  [16]byte
	size   int64
	sent   uint64
	active bool
	timer  *time.Timer
}

// ? The fixture keeps an immutable tar spool rather than Spot's native retained byte stream.
func (d *dataTickets) startDownload(ctx context.Context, conn *websocket.Conn, ticket dataTicket) {
	defer ticket.release()
	file, err := os.CreateTemp("", "spot-fixture-download-*")
	if err != nil {
		_ = conn.Close(websocket.StatusInternalError, "download unavailable")
		return
	}
	streamCtx, cancel := context.WithTimeout(ticket.ownerCtx, 2*time.Minute)
	x := &resumableDownload{owner: ticket.owner, ctx: streamCtx, cancel: cancel, file: file, active: true}
	_, _ = rand.Read(x.nonce[:])
	if x.nonce == [8]byte{} {
		x.nonce[0] = 1
	}
	_, _ = rand.Read(x.token[:])
	d.mu.Lock()
	if d.closed || streamCtx.Err() != nil || len(d.resumes) >= maxResumableDownloads {
		d.mu.Unlock()
		cancel()
		_ = file.Close()
		_ = os.Remove(file.Name())
		_ = rejectDataHandshake(ctx, conn, 6, errors.New("download unavailable"))
		return
	}
	if d.resumes == nil {
		d.resumes = make(map[[16]byte]*resumableDownload)
	}
	d.resumes[x.token] = x
	d.mu.Unlock()
	context.AfterFunc(streamCtx, func() {
		d.mu.Lock()
		delete(d.resumes, x.token)
		if x.timer != nil {
			x.timer.Stop()
		}
		d.mu.Unlock()
		_ = file.Close()
		_ = os.Remove(file.Name())
	})
	if err := x.welcome(ctx, conn); err != nil {
		cancel()
		return
	}
	if err := ticket.download(streamCtx, file); err != nil {
		cancel()
		_ = conn.Close(websocket.StatusInternalError, "data transfer failed")
		return
	}
	info, err := file.Stat()
	if err != nil {
		cancel()
		_ = conn.Close(websocket.StatusInternalError, "data transfer failed")
		return
	}
	x.size = info.Size()
	d.serveDownload(ctx, conn, x, 0)
}

func (x *resumableDownload) welcome(ctx context.Context, conn *websocket.Conn) error {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	var frame [32]byte
	frame[0] = 0x81
	copy(frame[1:17], x.token[:])
	binary.LittleEndian.PutUint32(frame[20:24], uint32(downloadResumeGrace.Milliseconds()))
	copy(frame[24:], x.nonce[:])
	return conn.Write(ctx, websocket.MessageBinary, frame[:])
}

func (d *dataTickets) resumeDownload(ctx context.Context, conn *websocket.Conn, hello dataHandshake) {
	d.mu.Lock()
	x := d.resumes[hello.token]
	if x == nil || x.ctx.Err() != nil {
		d.mu.Unlock()
		_ = rejectDataHandshake(ctx, conn, 1, errors.New("invalid reconnect token"))
		return
	}
	if x.active || hello.offset > x.sent {
		d.mu.Unlock()
		_ = rejectDataHandshake(ctx, conn, 6, errors.New("resume unavailable at this offset"))
		return
	}
	if !x.timer.Stop() {
		d.mu.Unlock()
		_ = rejectDataHandshake(ctx, conn, 1, errors.New("expired reconnect token"))
		return
	}
	delete(d.resumes, hello.token)
	_, _ = rand.Read(x.token[:])
	d.resumes[x.token] = x
	x.active = true
	d.mu.Unlock()
	if err := x.welcome(ctx, conn); err != nil {
		x.cancel()
		return
	}
	d.serveDownload(ctx, conn, x, hello.offset)
}

func (d *dataTickets) serveDownload(ctx context.Context, conn *websocket.Conn, x *resumableDownload, offset uint64) {
	defer func() {
		d.mu.Lock()
		defer d.mu.Unlock()
		if x.ctx.Err() == nil {
			x.active = false
			x.timer = time.AfterFunc(downloadResumeGrace, x.cancel)
		}
	}()
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	stop := context.AfterFunc(x.ctx, cancel)
	defer stop()
	go func() {
		defer cancel()
		halfClosed := false
		for {
			kind, data, err := conn.Read(ctx)
			if err != nil {
				return
			}
			if halfClosed || kind != websocket.MessageBinary || len(data) != 0 {
				_ = conn.Close(websocket.StatusPolicyViolation, "unexpected download input")
				return
			}
			halfClosed = true
		}
	}()
	part := io.NewSectionReader(x.file, int64(offset), x.size-int64(offset))
	buf := make([]byte, maxDataFrame)
	for {
		n, err := part.Read(buf)
		if n > 0 {
			if err := conn.Write(ctx, websocket.MessageBinary, buf[:n]); err != nil {
				return
			}
			offset += uint64(n)
			x.sent = max(x.sent, offset)
		}
		if err == io.EOF {
			if err := conn.Write(ctx, websocket.MessageBinary, nil); err == nil {
				_ = conn.Close(websocket.StatusNormalClosure, "")
			}
			return
		}
		if err != nil {
			x.cancel()
			return
		}
	}
}
