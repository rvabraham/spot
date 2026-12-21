package sessionapi

import (
	"errors"
	"slices"
	"sync"
	"time"

	"github.com/rvabraham/spot/server/sdk/apitypes"
)

type ClosePlace struct {
	Session apitypes.SessionID `json:"session_id,omitzero"`
	Window  apitypes.WindowID  `json:"window_id,omitzero"`
	Block   apitypes.BlockID   `json:"block_id,omitzero"`
}

type closeEntry struct {
	id      apitypes.SessionID
	restore func() (ClosePlace, error)
	release func()
	timer   *time.Timer
}

type CloseHistory struct {
	mu      sync.Mutex
	entries []*closeEntry
}

func (h *CloseHistory) Add(id apitypes.SessionID, ttl time.Duration, release func(), restore func() (ClosePlace, error)) {
	e := &closeEntry{id: id, release: release, restore: restore}
	h.mu.Lock()
	h.entries = append(h.entries, e)
	e.timer = time.AfterFunc(ttl, func() {
		h.mu.Lock()
		i := slices.Index(h.entries, e)
		if i >= 0 {
			h.entries = slices.Delete(h.entries, i, i+1)
		}
		h.mu.Unlock()
		if i >= 0 {
			e.release()
		}
	})
	h.mu.Unlock()
}

func (h *CloseHistory) Release(id apitypes.SessionID) {
	h.mu.Lock()
	var remove []*closeEntry
	h.entries = slices.DeleteFunc(h.entries, func(e *closeEntry) bool {
		if id.IsZero() || e.id == id {
			remove = append(remove, e)
			return true
		}
		return false
	})
	h.mu.Unlock()
	for _, e := range remove {
		e.timer.Stop()
		e.release()
	}
}

func (h *CloseHistory) Undo() (ClosePlace, error) {
	h.mu.Lock()
	if len(h.entries) == 0 {
		h.mu.Unlock()
		return ClosePlace{}, errors.New("not_found: nothing to undo")
	}
	e := h.entries[len(h.entries)-1]
	h.entries = slices.Delete(h.entries, len(h.entries)-1, len(h.entries))
	h.mu.Unlock()
	e.timer.Stop()
	out, err := e.restore()
	if err != nil {
		e.release()
	}
	return out, err
}
