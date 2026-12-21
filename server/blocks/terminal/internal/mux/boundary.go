package mux

import (
	"bytes"
	"errors"

	"github.com/rvabraham/spot/server/blocks/terminal/internal/kittyapc"
	"github.com/rvabraham/spot/server/blocks/terminal/internal/kittymedium"
)

type Boundary uint32

const (
	BoundaryGround Boundary = 1 << iota
	BoundaryAPCStart
)

func (t *Terminal) writeOutputLocked(p []byte, reply func([]byte)) error {
	var err error
	for len(p) != 0 {
		if t.kittyPrefix != 0 {
			p = t.holdLocked(p, reply)
			continue
		}
		mask := BoundaryAPCStart
		if len(t.pendingGround) != 0 {
			mask |= BoundaryGround
		}
		n, reached, b := t.vtWriteUntil(p, mask)
		if n > 0 {
			t.fanoutOutputLocked(p[:n])
			p = p[n:]
		}
		if reached&BoundaryGround != 0 {
			t.flushPendingLocked()
			err = errors.Join(err, t.applyPendingGroundMutationsLocked())
		}
		if reached&BoundaryAPCStart != 0 && (b == '_' || b == 0x9f) {
			t.kittyPrefix = b
			t.graphics.held = append(t.graphics.held[:0], '\x1b', '_')
		}
		if n == 0 && reached == 0 {
			t.vtWrite(p)
			t.fanoutOutputLocked(p)
			return err
		}
	}
	return err
}

func (t *Terminal) holdLocked(p []byte, reply func([]byte)) []byte {
	g := &t.graphics
	for len(p) != 0 {
		b := p[0]
		if g.transfer && bytes.HasSuffix(g.held, []byte{'\x1b'}) && b != '\\' {
			t.releasePendingAPCLocked()
			return p
		}
		g.held = append(g.held, b)
		p = p[1:]
		if !g.transfer {
			switch kittyapc.Decide(g.held) {
			case kittyapc.NeedMore:
				continue
			case kittyapc.Pass:
				t.releasePendingAPCLocked()
				return p
			case kittyapc.Hold:
				g.transfer = true
			}
		}
		if b == 0x18 || b == 0x1a || len(g.held) > 16<<10 {
			t.releasePendingAPCLocked()
			return p
		}
		if b == 0x9c || bytes.HasSuffix(g.held, []byte("\x1b\\")) {
			if reply == nil {
				reply = func([]byte) {}
			}
			written := false
			g.finishHold(func(p []byte) {
				written = true
				t.fanoutHeldLocked(p)
			}, reply, func(tx kittyapc.Transmission, err error, reply func([]byte)) {
				written = true
				t.failHoldLocked(tx, err, reply)
			})
			if !written {
				cancel := []byte{0x18}
				t.vtWrite(cancel)
				t.fanoutOutputLocked(cancel)
			}
			t.kittyPrefix = 0
			return p
		}
	}
	return p
}

func (t *Terminal) hasKittyImageLocked(id uint32) bool {
	return id != 0 && t.kittyImage != nil && t.kittyImage(id)
}

func (t *Terminal) failHoldLocked(tx kittyapc.Transmission, err error, reply func([]byte)) {
	if tx.SuppressesErrors() || tx.Control.Value('a') == "f" && !t.hasKittyImageLocked(uint32(tx.Control.Number('i'))) {
		t.fanoutHeldLocked(t.graphics.held)
		return
	}
	t.fanoutHeldLocked(tx.AppendQuiet(nil))
	if p := tx.AppendErrorResponse(nil, kittymedium.ErrorMessage(err)); len(p) != 0 {
		reply(p)
	}
}

func (t *Terminal) releasePendingAPCLocked() {
	if t.kittyPrefix != 0 {
		t.graphics.Flush(t.fanoutHeldLocked)
		t.kittyPrefix = 0
	}
}

func (t *Terminal) fanoutHeldLocked(p []byte) {
	// The APC introducer was already consumed and forwarded by WriteUntil.
	if len(p) > 2 {
		p = p[2:]
		t.vtWrite(p)
		t.fanoutOutputLocked(p)
	}
}

func (t *Terminal) fanoutOutputLocked(p []byte) {
	if t.observeOutput != nil {
		t.observeOutput(p)
	}
	if len(p) != 0 && len(t.clients)+len(t.leases) != 0 {
		t.stagePendingLocked(p)
	}
}
