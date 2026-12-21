package http

import (
	"context"
	"crypto/rand"
	"encoding/binary"
	"errors"
	"time"

	"github.com/coder/websocket"
	"github.com/rvabraham/spot/server/blocks/terminal"
	"github.com/rvabraham/spot/server/internal/session"
	"github.com/rvabraham/spot/server/sdk/apitypes"
)

const TerminalProtocol = "rex.data.terminal.v1"

const (
	terminalResumeGrace              = time.Minute
	terminalReplayBytes              = 256 << 10
	terminalDuplicate   rejectReason = 2
	terminalGap         rejectReason = 3
)

// dataTickets.mu owns transport tokens. The mux owns the retained byte stream.
type terminalData struct {
	nonce  uint64
	ctx    context.Context
	cancel context.CancelFunc
	lease  *terminal.OutputLease

	owner   string
	block   *terminalBlock
	token   [16]byte
	active  bool
	resumed bool
	timer   *time.Timer
}

func (s *terminalData) rejectOffset(offset uint64) rejectReason {
	gap, future := s.lease.ResumeOffset(offset)
	if gap {
		return terminalGap
	}
	if future {
		return 5
	}
	return 0
}

func (b *terminalBlock) resizeOwner() *string {
	if b.owner == "" {
		return nil
	}
	owner := b.owner
	return &owner
}

func (b *terminalBlock) resizeRecord() terminal.ResizeAPC {
	return terminal.ResizeAPC{Cols: b.wraps.columns, Rows: b.wraps.rows, CellWidth: b.cellWidth, CellHeight: b.cellHeight, Owner: b.owner}
}

func (scope *connectionScope) issueTerminalData(sess *session.Session, id apitypes.BlockID, ref string) (fileTicketResult, error) {
	if !terminal.SnapshotsAvailable && scope.apiRevision < PreviewRevision {
		return fileTicketResult{}, errors.New("not_supported: terminal snapshots require a Ghostty build")
	}
	if ref != "terminal" {
		return fileTicketResult{}, session.ErrBlockNotFound
	}
	var block *terminalBlock
	err := sess.WithBlockImplementation(id, func(impl session.BlockImplementation) error {
		var ok bool
		block, ok = impl.(*terminalBlock)
		if !ok {
			return session.ErrBlockNotFound
		}
		return nil
	})
	if err != nil {
		return fileTicketResult{}, err
	}
	ticket, err := scope.data.issue(dataTicket{owner: scope.id, ttl: blockDataTicketTTL, terminal: func(ctx context.Context, conn *websocket.Conn) {
		scope.data.startTerminalData(ctx, conn, scope.id, block)
	}})
	return fileTicketResult{ticket, blockDataTicketTTL.Milliseconds()}, err
}

func (d *dataTickets) startTerminalData(ctx context.Context, conn *websocket.Conn, owner string, block *terminalBlock) {
	var nonce [8]byte
	stream := &terminalData{owner: owner, block: block}
	if _, err := rand.Read(nonce[:]); err != nil {
		_ = rejectDataHandshake(ctx, conn, 6, err)
		return
	}
	if _, err := rand.Read(stream.token[:]); err != nil {
		_ = rejectDataHandshake(ctx, conn, 6, err)
		return
	}
	stream.nonce = max(1, binary.LittleEndian.Uint64(nonce[:]))
	stream.ctx, stream.cancel = context.WithCancel(context.Background())
	d.mu.Lock()
	if d.closed {
		d.mu.Unlock()
		stream.cancel()
		_ = rejectDataHandshake(ctx, conn, 6, errors.New("terminal stream unavailable"))
		return
	}
	for _, existing := range d.terminalResumes {
		if existing.active && existing.owner == owner && existing.block == block && existing.ctx.Err() == nil {
			d.mu.Unlock()
			stream.cancel()
			_ = rejectDataHandshake(ctx, conn, terminalDuplicate, errors.New("client already has a terminal stream for this block"))
			return
		}
	}
	if d.terminalResumes == nil {
		d.terminalResumes = make(map[[16]byte]*terminalData)
	}
	stream.active = true
	d.terminalResumes[stream.token] = stream
	d.mu.Unlock()
	context.AfterFunc(stream.ctx, func() {
		d.mu.Lock()
		delete(d.terminalResumes, stream.token)
		if stream.timer != nil {
			stream.timer.Stop()
		}
		d.mu.Unlock()
	})
	block.mu.Lock()
	if block.closed || stream.ctx.Err() != nil {
		block.mu.Unlock()
		stream.cancel()
		_ = rejectDataHandshake(ctx, conn, 1, errors.New("terminal closed"))
		return
	}
	lease, err := block.outputMux().RegisterLease(stream.nonce, block.resizeRecord(), terminalReplayBytes, stream.cancel)
	if err != nil {
		block.mu.Unlock()
		stream.cancel()
		_ = rejectDataHandshake(ctx, conn, 6, err)
		return
	}
	stream.lease = lease
	context.AfterFunc(stream.ctx, lease.Remove)
	block.mu.Unlock()
	d.serveTerminalData(ctx, conn, stream, 0)
}

func (d *dataTickets) resumeTerminal(ctx context.Context, conn *websocket.Conn, hello dataHandshake) {
	var next [16]byte
	if _, err := rand.Read(next[:]); err != nil {
		_ = rejectDataHandshake(ctx, conn, 6, err)
		return
	}
	d.mu.Lock()
	stream := d.terminalResumes[hello.token]
	if stream == nil || stream.ctx.Err() != nil {
		d.mu.Unlock()
		_ = rejectDataHandshake(ctx, conn, 1, errors.New("invalid terminal token"))
		return
	}
	if stream.active {
		d.mu.Unlock()
		_ = rejectDataHandshake(ctx, conn, 6, errors.New("terminal stream still active"))
		return
	}
	reason := stream.rejectOffset(hello.offset)
	if reason != 0 {
		d.mu.Unlock()
		_ = rejectDataHandshake(ctx, conn, reason, errors.New("terminal offset unavailable"))
		return
	}
	if !stream.timer.Stop() {
		d.mu.Unlock()
		_ = rejectDataHandshake(ctx, conn, 1, errors.New("expired terminal token"))
		return
	}
	delete(d.terminalResumes, stream.token)
	stream.token, stream.active = next, true
	stream.resumed = true
	d.terminalResumes[next] = stream
	d.mu.Unlock()
	d.serveTerminalData(ctx, conn, stream, hello.offset)
}

func (d *dataTickets) serveTerminalData(ctx context.Context, conn *websocket.Conn, stream *terminalData, offset uint64) {
	defer func() {
		d.mu.Lock()
		defer d.mu.Unlock()
		if stream.ctx.Err() == nil {
			if stream.resumed {
				// ? Both copied builds rejected a retry below the end of catch-up.
				stream.lease.SealCatchup()
			}
			stream.active = false
			stream.timer = time.AfterFunc(terminalResumeGrace, stream.cancel)
		}
	}()
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	stop := context.AfterFunc(stream.ctx, cancel)
	defer stop()
	go func() {
		defer cancel()
		for {
			// Native terminal data messages do not carry keyboard input.
			if _, _, err := conn.Read(ctx); err != nil {
				return
			}
		}
	}()
	write := func(p []byte) error {
		ioCtx, done := context.WithTimeout(ctx, 5*time.Second)
		defer done()
		return conn.Write(ioCtx, websocket.MessageBinary, p)
	}
	var frame [32]byte
	frame[0] = 0x81
	copy(frame[1:17], stream.token[:])
	binary.LittleEndian.PutUint32(frame[20:], uint32(terminalResumeGrace.Milliseconds()))
	binary.LittleEndian.PutUint64(frame[24:], stream.nonce)
	if write(frame[:]) != nil {
		return
	}
	for ctx.Err() == nil {
		payload, changed, gap, finished := stream.lease.Chunk(offset, maxDataFrame)
		if gap {
			_ = conn.Close(websocket.StatusPolicyViolation, "terminal replay gap")
			return
		}
		if len(payload) > 0 {
			if write(payload) != nil {
				return
			}
			offset += uint64(len(payload))
			stream.lease.MarkSent(offset)
			continue
		}
		if finished {
			return
		}
		select {
		case <-ctx.Done():
		case <-changed:
		}
	}
}
