package filesystem

import (
	"context"
	"io"
)

type fsBlock interface {
	downloadBeginAPI
	uploadBeginAPI
}

func (b *Block) API() fsBlock { return b }

// ? The fixture uses a writer in place of the SDK snapshot filesystem.
func (b *Block) Snapshot(ctx context.Context, _ io.Writer) error { return ctx.Err() }

// ? The fixture models only the client-detach event.
func (b *Block) Event(detachedClient string) {
	if detachedClient == "" {
		return
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	b.releaseWaiting(func(_ string, item transfer) bool { return item.client == detachedClient })
}
