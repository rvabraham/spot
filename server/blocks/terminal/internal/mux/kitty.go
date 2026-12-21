package mux

import (
	"bytes"
	"compress/flate"
	"encoding/base64"

	"github.com/rvabraham/spot/server/blocks/terminal/internal/kittyapc"
	"github.com/rvabraham/spot/server/blocks/terminal/internal/kittymedium"
	"github.com/rvabraham/spot/server/blocks/terminal/internal/parzlib"
)

type GraphicsOutput struct {
	held     []byte
	transfer bool
	encoder  *parzlib.Encoder
}

func (g *GraphicsOutput) Write(p []byte, output, reply func([]byte)) {
	for len(p) != 0 {
		if len(g.held) == 0 {
			i := bytes.IndexByte(p, '\x1b')
			if i == -1 {
				output(p)
				return
			}
			if i > 0 {
				output(p[:i])
			}
			g.held = append(g.held, p[i])
			p = p[i+1:]
			continue
		}
		g.held = append(g.held, p[0])
		p = p[1:]
		if !g.transfer {
			switch kittyapc.Decide(g.held) {
			case kittyapc.NeedMore:
				continue
			case kittyapc.Pass:
				if len(g.held) == 2 && g.held[1] == '\x1b' {
					output(g.held[:1])
					g.held = g.held[:1]
					continue
				}
				g.Flush(output)
				continue
			case kittyapc.Hold:
				g.transfer = true
			}
		}
		last := g.held[len(g.held)-1]
		if last == 0x18 || last == 0x1a {
			g.Flush(output)
			continue
		}
		if !bytes.HasSuffix(g.held, []byte("\x1b\\")) && last != 0x9c {
			if len(g.held) > 16<<10 {
				g.Flush(output)
			}
			continue
		}
		g.finishHoldLocked(output, reply)
	}
}

func (g *GraphicsOutput) finishHoldLocked(output, reply func([]byte)) {
	g.finishHold(output, reply, g.failHoldLocked)
}

func (g *GraphicsOutput) finishHold(output, reply func([]byte), fail func(kittyapc.Transmission, error, func([]byte))) {
	tx, ok := kittyapc.Inspect(g.held)
	if !ok {
		g.releaseHoldLocked(output)
		return
	}
	defer g.resetHoldLocked()
	image, err := kittymedium.AppendImage(nil, tx, kittymedium.DefaultOptions())
	if err != nil {
		fail(tx, err, reply)
		return
	}
	image, compressed := g.finishCompressedRewriteLocked(tx, image)
	payload := base64.StdEncoding.AppendEncode(nil, image)
	if tx.Control.Value('a') == "q" {
		g.answerQueryLocked(tx, payload, compressed, output)
	} else {
		output(tx.AppendDirect(nil, payload, compressed))
	}
}

func (g *GraphicsOutput) answerQueryLocked(tx kittyapc.Transmission, payload []byte, compressed bool, output func([]byte)) {
	output(tx.AppendDirectQuery(nil, payload, compressed))
}

func (g *GraphicsOutput) failHoldLocked(tx kittyapc.Transmission, err error, reply func([]byte)) {
	if response := tx.AppendErrorResponse(nil, kittymedium.ErrorMessage(err)); len(response) != 0 {
		reply(response)
	}
}

func (g *GraphicsOutput) finishCompressedRewriteLocked(tx kittyapc.Transmission, image []byte) ([]byte, bool) {
	if tx.Control.Value('o') == "z" {
		return image, true
	}
	if tx.Compressible() && len(image) >= 64<<10 {
		if g.encoder == nil {
			g.encoder = parzlib.New(flate.DefaultCompression, 1<<20, 8)
		}
		if p, err := g.encoder.Append(nil, image); err == nil && len(p) <= len(image)-len(image)/8 {
			return p, true
		}
	}
	return image, false
}

func (g *GraphicsOutput) Flush(output func([]byte)) {
	g.releaseHoldLocked(output)
}

func (g *GraphicsOutput) releaseHoldLocked(output func([]byte)) {
	if len(g.held) != 0 {
		output(g.held)
	}
	g.resetHoldLocked()
}

func (g *GraphicsOutput) resetHoldLocked() {
	g.held = g.held[:0]
	g.transfer = false
}
