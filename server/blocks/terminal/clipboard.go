package terminal

import (
	"encoding/json"
	"hash/maphash"
	"sync"
	"time"
)

type recentCopy struct {
	mu   sync.Mutex
	hash uint64
	size int
	at   time.Time
}

var clipboardHashSeed = maphash.MakeSeed()

func (r *recentCopy) remember(text string, now time.Time) {
	hash := maphash.String(clipboardHashSeed, text)
	r.mu.Lock()
	defer r.mu.Unlock()
	r.hash, r.size, r.at = hash, len(text), now
}

func (r *recentCopy) matches(text string, now time.Time) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return !r.at.IsZero() && now.Sub(r.at) <= time.Second &&
		r.size == len(text) && r.hash == maphash.String(clipboardHashSeed, text)
}

type ClipboardWrites struct {
	childCopy recentCopy
	pending   chan string
	done      chan struct{}
	mu        sync.Mutex
}

func StartClipboardWrites(stop <-chan struct{}, store func(string)) *ClipboardWrites {
	w := &ClipboardWrites{pending: make(chan string, 1), done: make(chan struct{})}
	go w.runClipboard(stop, store)
	return w
}

func (w *ClipboardWrites) WriteChild(text string) {
	w.childCopy.remember(text, time.Now())
	w.enqueue(text)
}

func (w *ClipboardWrites) WriteObserved(text string) bool {
	return !w.childCopy.matches(text, time.Now()) && w.enqueue(text)
}

func (w *ClipboardWrites) enqueue(text string) bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	select {
	case <-w.done:
		return false
	default:
	}
	select {
	case w.pending <- text:
		return true
	default:
	}
	select {
	case <-w.pending:
	default:
	}
	w.pending <- text
	return true
}

func (w *ClipboardWrites) runClipboard(stop <-chan struct{}, store func(string)) {
	defer close(w.done)
	for {
		select {
		case <-stop:
			return
		default:
		}
		select {
		case <-stop:
			return
		case text := <-w.pending:
			store(text)
		}
	}
}

func (w *ClipboardWrites) Wait() {
	<-w.done
}

type ClipboardWritten struct {
	Text  string `json:"text,omitempty"`
	ID    uint64 `json:"id"`
	Bytes int    `json:"bytes"`
}

func (r *Results) StoreClipboard(text string) ClipboardWritten {
	id, _ := r.store("clipboard", text, time.Now())
	return clipboardEvent(text, id)
}

func (r *Results) StoreSelection(text string) ClipboardWritten {
	id, _ := r.store("selection", text, time.Now())
	return clipboardEvent(text, id)
}

func clipboardEvent(text string, id uint64) ClipboardWritten {
	event := ClipboardWritten{text, id, len(text)}
	if !fitsInEvent(len(text), event) {
		event.Text = ""
	}
	return event
}

func fitsInEvent(size int, value any) bool {
	const limit = 48 << 10
	if size > limit {
		return false
	}
	data, err := json.Marshal(value)
	return err == nil && len(data) <= limit
}
