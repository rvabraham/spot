package http

import (
	"context"
	"slices"

	"github.com/rvabraham/spot/server/blocks/terminal"
)

func (b *terminalBlock) setTheme(ctx context.Context, in terminal.Theme) (any, error) {
	vt, err := in.Sequence()
	if err != nil {
		return nil, err
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if scope, _ := ctx.Value(connectionKey{}).(*connectionScope); scope != nil {
		at := slices.IndexFunc(b.themes, func(t terminalDesiredTheme) bool { return t.client == scope.id })
		if at >= 0 {
			b.themes = slices.Delete(b.themes, at, at+1)
		}
		b.themes = append([]terminalDesiredTheme{{scope.id, vt}}, b.themes...)
		if b.owner != "" && b.owner != scope.id {
			return struct{}{}, nil
		}
	}
	b.applyTheme(vt)
	return struct{}{}, nil
}

type terminalDesiredTheme struct {
	client string
	vt     []byte
}

// ? The fixture sets colors through OSC; it does not answer color-scheme queries.
func (b *terminalBlock) applyTheme(vt []byte) {
	b.theme = vt
	update := append([]byte("\x1b]104\x1b\\\x1b]110\x1b\\\x1b]111\x1b\\\x1b]112\x1b\\"), vt...)
	_ = b.outputMux().WriteTheme(update)
}
