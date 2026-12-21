package server

import (
	"context"
	"sync"
	"time"

	"github.com/rvabraham/spot/server/sdk/apitypes"
)

type undoCloseOutput struct {
	SessionID apitypes.SessionID `json:"session_id,omitzero"`
	WindowID  apitypes.WindowID  `json:"window_id,omitzero"`
	BlockID   apitypes.BlockID   `json:"block_id,omitzero"`
}

type undoCloseEntry struct {
	restore func(context.Context) (undoCloseOutput, error)
	release func()
	timer   *time.Timer
}

type undoCloseStacks struct {
	mu       sync.Mutex
	byClient map[*Stream][]*undoCloseEntry
}

// ? Clean held sessions use callback entries in place of the native undo manager.
func (u *undoCloseStacks) add(stream *Stream, entry undoCloseEntry) {
	u.mu.Lock()
	if stream.isClosed() {
		u.mu.Unlock()
		entry.release()
		return
	}
	if u.byClient == nil {
		u.byClient = make(map[*Stream][]*undoCloseEntry)
	}
	u.byClient[stream] = append(u.byClient[stream], &entry)
	entry.timer = time.AfterFunc(time.Minute, func() {
		u.mu.Lock()
		entries := u.byClient[stream]
		for i, item := range entries {
			if item == &entry {
				entries = append(entries[:i], entries[i+1:]...)
				if len(entries) == 0 {
					delete(u.byClient, stream)
				} else {
					u.byClient[stream] = entries
				}
				u.mu.Unlock()
				entry.release()
				return
			}
		}
		u.mu.Unlock()
	})
	u.mu.Unlock()
}

func (u *undoCloseStacks) lookup(stream *Stream) *undoCloseEntry {
	u.mu.Lock()
	defer u.mu.Unlock()
	entries := u.byClient[stream]
	if len(entries) == 0 {
		return nil
	}
	last := len(entries) - 1
	entry := entries[last]
	entries[last] = nil
	if last == 0 {
		delete(u.byClient, stream)
	} else {
		u.byClient[stream] = entries[:last]
	}
	entry.timer.Stop()
	return entry
}

func (u *undoCloseStacks) undoClose(ctx context.Context, stream *Stream) (undoCloseOutput, error) {
	if err := ctx.Err(); err != nil {
		return undoCloseOutput{}, err
	}
	entry := u.lookup(stream)
	if entry == nil {
		return undoCloseOutput{}, actionErrorf("not_found", "nothing to undo")
	}
	out, err := entry.restore(ctx)
	if err != nil {
		entry.release()
	}
	return out, err
}

func (u *undoCloseStacks) release(stream *Stream) {
	u.mu.Lock()
	entries := u.byClient[stream]
	delete(u.byClient, stream)
	u.mu.Unlock()
	for _, entry := range entries {
		entry.timer.Stop()
		entry.release()
	}
}
