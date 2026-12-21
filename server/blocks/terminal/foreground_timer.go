package terminal

import (
	"sync"
	"time"
)

const foregroundDelay = 100 * time.Millisecond
const foregroundMaxDelay = time.Second

type ForegroundTimer struct {
	mu            sync.Mutex
	timer         *time.Timer
	first, latest time.Time
	stopped       bool
	check         func()
}

func NewForegroundTimer(check func()) *ForegroundTimer {
	return &ForegroundTimer{check: check}
}

func RequestProcessChanged(timer *ForegroundTimer, emit func(string, any)) {
	if timer != nil && emit != nil {
		timer.Schedule()
	}
}

func (t *ForegroundTimer) Schedule() {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.stopped {
		return
	}
	now := time.Now()
	if t.first.IsZero() {
		t.first = now
		t.timer = time.AfterFunc(foregroundDelay, t.fire)
	}
	t.latest = now
}

func foregroundDue(first, latest, now time.Time) time.Duration {
	return min(foregroundDelay-now.Sub(latest), foregroundMaxDelay-now.Sub(first))
}

func (t *ForegroundTimer) fire() {
	t.mu.Lock()
	if t.stopped {
		t.mu.Unlock()
		return
	}
	if delay := foregroundDue(t.first, t.latest, time.Now()); delay > 0 {
		t.timer.Reset(delay)
		t.mu.Unlock()
		return
	}
	t.first = time.Time{}
	t.timer = nil
	t.mu.Unlock()
	t.check()
}

func (t *ForegroundTimer) Stop() {
	if t == nil {
		return
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	t.stopped = true
	if t.timer != nil {
		t.timer.Stop()
		t.timer = nil
	}
}

type Lifetime struct {
	closeOnce sync.Once
}

func (l *Lifetime) Close(stop func(), timer *ForegroundTimer, closeUploads, stopChild func(), done <-chan struct{}, ports *PortWatch, free func()) error {
	l.closeOnce.Do(func() {
		stop()
		timer.Stop()
		closeUploads()
		stopChild()
		<-done
		ports.End()
		free()
	})
	return nil
}
