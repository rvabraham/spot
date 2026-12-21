package terminal

import (
	"sync"
	"time"

	"github.com/rvabraham/spot/server/internal/programresume/trust"
)

var resumeRedetectDelays = [...]time.Duration{time.Second, 5 * time.Second}

type ResumeRedetectTimer struct {
	mu         sync.Mutex
	timer      *time.Timer
	generation uint64
	stopped    bool
}

func (t *ResumeRedetectTimer) RequestDetect(policy *trust.Policy, current func() *trust.Policy, check func()) {
	if current != nil && policy.CanDetect() {
		t.Schedule(func() {
			if current().CanDetect() {
				check()
			}
		})
	}
}

func (t *ResumeRedetectTimer) Schedule(check func()) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.stopped {
		return
	}
	if t.timer != nil {
		t.timer.Stop()
	}
	t.generation++
	gen := t.generation
	t.timer = time.AfterFunc(resumeRedetectDelays[0], func() { t.redetect(gen, 0, check) })
}

func (t *ResumeRedetectTimer) redetect(gen uint64, attempt int, check func()) {
	t.mu.Lock()
	if t.stopped || gen != t.generation {
		t.mu.Unlock()
		return
	}
	t.timer = nil
	if next := attempt + 1; next < len(resumeRedetectDelays) {
		t.timer = time.AfterFunc(resumeRedetectDelays[next]-resumeRedetectDelays[attempt],
			func() { t.redetect(gen, next, check) })
	}
	t.mu.Unlock()
	check()
}

func (t *ResumeRedetectTimer) Stop() {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.stopped = true
	if t.timer != nil {
		t.timer.Stop()
		t.timer = nil
	}
}
