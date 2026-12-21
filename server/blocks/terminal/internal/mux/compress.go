package mux

import (
	"runtime"
	"time"
)

type CompressionResult uint8

const (
	CompressionUnsupported CompressionResult = iota
	CompressionPending
	CompressionComplete
)

type compression struct {
	delay    time.Duration
	activity func() uint64
	run      func() CompressionResult
	token    uint64
	seen     bool
	deadline time.Time
	timer    *compressTimer
	guard    func(func())
}

type compressTimer struct {
	timer *time.Timer
}

func WithScrollbackCompression(delay time.Duration, activity func() uint64, run func() CompressionResult, guard func(func())) Option {
	return func(t *Terminal) {
		t.compression = compression{delay: delay, activity: activity, run: run, guard: guard}
	}
}

func (t *Terminal) armCompressTimerLocked() {
	c := &t.compression
	if c.delay <= 0 || c.activity == nil || c.run == nil || t.closed || t.complete || t.suspended != nil {
		return
	}
	token := c.activity()
	if token == c.token && c.seen {
		return
	}
	c.token, c.seen = token, true
	c.deadline = time.Now().Add(c.delay)
	if c.timer == nil {
		t.scheduleCompressionLocked(c.delay)
	}
}

func (t *Terminal) scheduleCompressionLocked(delay time.Duration) {
	c := &t.compression
	timer := new(compressTimer)
	timer.timer = time.AfterFunc(delay, func() { t.compressTimerFired(timer) })
	c.timer = timer
}

func (t *Terminal) compressTimerFired(timer *compressTimer) {
	t.mu.Lock()
	c := &t.compression
	if c.timer != timer {
		t.mu.Unlock()
		return
	}
	c.timer = nil
	if t.closed || t.complete || t.suspended != nil {
		t.mu.Unlock()
		return
	}
	if remaining := time.Until(c.deadline); remaining > 0 {
		t.scheduleCompressionLocked(remaining)
		t.mu.Unlock()
		return
	}
	token, seq := c.token, t.outputSeq
	t.mu.Unlock()
	t.compressPass(token, seq)
}

func (t *Terminal) compressPass(token, seq uint64) {
	for {
		result := CompressionUnsupported
		step := func() {
			t.mu.Lock()
			c := &t.compression
			if !t.closed && !t.complete && t.suspended == nil && token == c.token && seq == t.outputSeq {
				result = c.run()
				if result == CompressionComplete {
					t.dropIdleCachesLocked()
				}
			}
			t.mu.Unlock()
		}
		if guard := t.compression.guard; guard != nil {
			guard(step)
		} else {
			step()
		}
		if result != CompressionPending {
			return
		}
		runtime.Gosched()
	}
}
