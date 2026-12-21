package terminal

import (
	"context"
	"sync"
	"time"
)

const portsReplyLimit = 48 << 10

type PortWatch struct {
	scanMu sync.Mutex
	last   PortsResp
	sent   portsSent
	mu     sync.Mutex
	ended  bool
	stop   context.CancelFunc
	hints  chan struct{}
	wake   chan struct{}
	active InputActivity
}

func (w *PortWatch) Start(ctx context.Context, tick func(context.Context)) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.ended || w.stop != nil {
		return
	}
	ctx, w.stop = context.WithCancel(ctx)
	w.hints = make(chan struct{}, 1)
	w.wake = make(chan struct{}, 1)
	w.active.Note()
	go w.watch(ctx.Done(), w.hints, func() { tick(ctx) })
}

func (w *PortWatch) NoteActivity() {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.wake == nil {
		return
	}
	if time.Since(w.active.LastInput()) >= time.Minute {
		select {
		case w.wake <- struct{}{}:
		default:
		}
	}
	w.active.Note()
}

func (w *PortWatch) RequestChange(emit func(string, any)) {
	if emit == nil {
		return
	}
	hints := w.handle()
	select {
	case hints <- struct{}{}:
	default:
	}
}

func (w *PortWatch) handle() chan struct{} {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.hints
}

func (w *PortWatch) watch(done <-chan struct{}, hints <-chan struct{}, tick func()) {
	w.mu.Lock()
	wake := w.wake
	w.mu.Unlock()
	timer := time.NewTimer(time.Second)
	defer timer.Stop()
	defer w.End()
	for {
		select {
		case <-done:
			return
		case <-timer.C:
			if time.Since(w.active.LastInput()) >= time.Minute {
				timer.Reset(5 * time.Minute)
			} else {
				timer.Reset(time.Second)
			}
		case <-hints:
		case <-wake:
			timer.Reset(time.Second)
			continue
		}
		select {
		case <-done:
			return
		default:
			tick()
		}
	}
}

func (w *PortWatch) End() {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.ended = true
	w.hints = nil
	w.wake = nil
	if w.stop != nil {
		w.stop()
		w.stop = nil
	}
}

func (p PortsResp) BoundedReply(results *Results) (PortsResp, error) {
	return p.LimitReply(portsReplyLimit, results)
}

func (w *PortWatch) Reply(ctx context.Context, done <-chan struct{}, pid int) PortsResp {
	w.scanMu.Lock()
	defer w.scanMu.Unlock()
	return w.currentPorts(ctx, done, pid)
}

func (w *PortWatch) PublishChange(ctx context.Context, done <-chan struct{}, pid int, changed func(PortsResp)) {
	w.scanMu.Lock()
	defer w.scanMu.Unlock()
	if changed == nil {
		return
	}
	w.portsChangedAction(w.currentPorts(ctx, done, pid), changed)
}

func (w *PortWatch) currentPorts(ctx context.Context, done <-chan struct{}, pid int) PortsResp {
	ctx, cancel := context.WithTimeout(ctx, time.Second)
	defer cancel()
	result := PortsResp{Status: "ok", Ports: []ListeningPort{}, Processes: []PortOwner{}}
	select {
	case <-done:
	default:
		w.mu.Lock()
		ended := w.ended
		w.mu.Unlock()
		if !ended {
			result = scanPorts(ctx, pid, w.last.Processes)
		}
	}
	result.Status = result.Status.Normalize()
	result = result.WithTimestamps(w.last, time.Now().UTC())
	w.last = result
	return result
}

func (w *PortWatch) portsChangedAction(result PortsResp, changed func(PortsResp)) {
	if w.sent.shouldSend(result) {
		changed(result)
	}
}
