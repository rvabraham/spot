package session

import (
	"errors"
	"fmt"
	"sync"
)

// ? The sentinel's text and identity are recovered; its source name is inferred.
var ErrLimitReached = errors.New("limit reached")

type BlockLimiter struct {
	mu   sync.Mutex
	max  int
	used int
}

func NewBlockLimiter(max int) *BlockLimiter {
	if max < 1 {
		return nil
	}
	return &BlockLimiter{max: max}
}

func (l *BlockLimiter) acquire() error {
	if l == nil {
		return nil
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.used >= l.max {
		return fmt.Errorf("%w: the server already has its maximum of %d blocks; close one before creating another", ErrLimitReached, l.max)
	}
	l.used++
	return nil
}

func (l *BlockLimiter) release() {
	if l == nil {
		return
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.used > 0 {
		l.used--
	}
}

func (w *Window) validatePaneLimitLocked(added int) error {
	if w.maxPanes == 0 {
		return nil
	}
	count := w.layout.Count() + added
	if count <= w.maxPanes {
		return nil
	}
	return fmt.Errorf("%w: window %s would have %d panes, more than its maximum of %d; close a pane or use another window", ErrLimitReached, w.id, count, w.maxPanes)
}
