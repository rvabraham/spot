package mux

import (
	"io"
	"os"
	"time"
)

type Child struct {
	PID                 int
	IsShell             bool
	ResumedProgram      string
	ResumedProgramMatch string
	Primary             *os.File
	CgroupID            uint64
	Waited              <-chan struct{}
	ReplicaDevice       string
	ForegroundPID       func() int
	ProcessEntries      func([]int) []int
	InputMode           func() (any, error)
}

func WithChild(child Child) Option { return func(t *Terminal) { t.child = child } }
func WithExitCallback(fn func(ChildExitedAPC)) Option {
	return func(t *Terminal) { t.exitCallback = fn }
}
func WithOutputBurstCallback(fn func(*Terminal)) Option {
	return func(t *Terminal) { t.outputBurstCallback = fn }
}

func (t *Terminal) ChildPID() int                { return t.child.PID }
func (t *Terminal) ChildIsShell() bool           { return t.child.IsShell }
func (t *Terminal) ResumedProgram() string       { return t.child.ResumedProgram }
func (t *Terminal) ResumedProgramMatch() string  { return t.child.ResumedProgramMatch }
func (t *Terminal) Primary() *os.File            { return t.child.Primary }
func (t *Terminal) CgroupID() uint64             { return t.child.CgroupID }
func (t *Terminal) ChildWaited() <-chan struct{} { return t.child.Waited }
func (t *Terminal) ReplicaDevice() string        { return t.child.ReplicaDevice }

func (t *Terminal) ForegroundPID() int {
	if t.child.ForegroundPID != nil {
		return t.child.ForegroundPID()
	}
	return 0
}

func (t *Terminal) AppendProcessEntries(dst []int) []int {
	if t.child.ProcessEntries != nil {
		return t.child.ProcessEntries(dst)
	}
	return dst
}

func (t *Terminal) InputMode() (any, error) {
	if t.child.InputMode != nil {
		return t.child.InputMode()
	}
	return nil, errClosed
}

func (t *Terminal) Wait() ChildExitedAPC {
	<-t.done
	if t.child.Waited != nil {
		<-t.child.Waited
	}
	return t.exited
}

func (t *Terminal) Complete(exit ChildExitedAPC) {
	t.mu.Lock()
	if t.complete {
		t.mu.Unlock()
		return
	}
	t.completeOutput(exit)
	t.mu.Unlock()
	if t.exitCallback != nil {
		t.exitCallback(exit)
	}
}

func (t *Terminal) completeOutput(exit ChildExitedAPC) {
	if !t.closed {
		if t.vtWriteUntil != nil {
			t.releasePendingAPCLocked()
		} else {
			t.graphics.Flush(func(p []byte) { _ = t.writeVTLocked(p) })
		}
	} else {
		t.graphics = GraphicsOutput{}
	}
	t.flushPendingLocked()
	if !t.closed && t.restoreLocked() == nil {
		t.stampActivityLocked()
		if t.atGround != nil && !t.atGround() {
			cancel := []byte{0x18}
			t.enqueueBytesLocked(cancel)
			if t.vtWrite != nil {
				t.vtWrite(cancel)
			}
			if t.observeOutput != nil {
				t.observeOutput(cancel)
			}
		}
		_ = t.applyGroundMutationsLocked(t.takePendingGroundMutationsLocked())
	}
	t.enqueueEncodableLocked(exit)
	t.complete, t.exited = true, exit
	for lease := range t.leases {
		lease.finished = true
		close(lease.changed)
		lease.changed = make(chan struct{})
	}
	t.armParkTimerLocked()
	close(t.done)
	t.ready.Broadcast()
}

func (t *Terminal) stagePendingLocked(p []byte) {
	if t.pendingOutput != nil && len(t.pendingOutput.data)+len(p) > cap(t.pendingOutput.data) {
		t.flushPendingLocked()
	}
	if t.pendingOutput == nil {
		t.pendingOutput = t.chunks.acquireEmpty(max(64<<10, len(p)))
		t.pendingOutput.data = t.pendingOutput.data[:0]
	}
	t.pendingOutput.data = append(t.pendingOutput.data, p...)
}

func (t *Terminal) flushPendingLocked() {
	if t.pendingOutput != nil {
		t.fanoutLocked(t.pendingOutput)
		t.pendingOutput = nil
	}
}

func (t *Terminal) writeVTLocked(p []byte) error {
	if t.vtWrite != nil {
		t.vtWrite(p)
	}
	t.stagePendingLocked(p)
	if t.atGround != nil && t.atGround() && len(t.pendingGround) != 0 {
		t.flushPendingLocked()
		return t.applyPendingGroundMutationsLocked()
	}
	return nil
}

func (t *Terminal) processOutputIdle() {
	t.mu.Lock()
	active := !t.closed
	if active {
		t.armParkTimerLocked()
		t.flushPendingLocked()
	}
	t.mu.Unlock()
	if active && t.outputBurstCallback != nil {
		t.outputBurstCallback(t)
	}
}

func (t *Terminal) nextReadBufferLocked() []byte {
	if t.readChunk == nil {
		t.setReadChunkLocked(t.chunks.acquireEmpty(4096))
	}
	return t.readChunk.data
}

func (t *Terminal) setReadChunkLocked(c *outputChunk) {
	if t.readChunk != nil {
		t.chunks.release(t.readChunk)
	}
	t.readChunk = c
}

func (t *Terminal) ReadPTYOutput(r io.Reader, process func([]byte, func() error) error, reply func([]byte)) error {
	t.mu.Lock()
	if t.closed || t.reading {
		t.mu.Unlock()
		return errClosed
	}
	t.reading = true
	p := t.nextReadBufferLocked()
	t.mu.Unlock()
	defer func() {
		t.mu.Lock()
		t.reading = false
		t.setReadChunkLocked(nil)
		t.mu.Unlock()
	}()
	for {
		n, err := r.Read(p)
		if n > 0 {
			if e := process(p[:n], func() error {
				_, e := t.processOutput(p[:n], reply)
				t.processOutputIdle()
				return e
			}); e != nil {
				return e
			}
		}
		if err != nil {
			return err
		}
	}
}

func (t *Terminal) Lock(fn func() error) error {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.closed {
		return errClosed
	}
	if err := t.restoreLocked(); err != nil {
		return err
	}
	t.stampActivityLocked()
	return fn()
}

func (t *Terminal) Wake() error {
	return t.Lock(func() error { return nil })
}

func (t *Terminal) Inspect(fn func() error) error {
	t.mu.Lock()
	defer t.mu.Unlock()
	return fn()
}

func (t *Terminal) Peek() ([]byte, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.closed {
		return nil, errClosed
	}
	if t.suspended != nil {
		return t.suspended.read()
	}
	return t.snapshotLocked()
}

func (t *Terminal) PeekModes(read func() any) (any, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.closed {
		return nil, errClosed
	}
	if t.suspended != nil {
		return t.suspended.modes, nil
	}
	return read(), nil
}

func WithReaderParking(window time.Duration, park func()) Option {
	return func(t *Terminal) { t.parkWindow, t.parkReader = window, park }
}

type parkTimer struct {
	timer *time.Timer
	seq   uint64
}

func (t *Terminal) armParkTimerLocked() {
	if t.closed || t.complete {
		if t.parkTimer != nil {
			t.parkTimer.timer.Stop()
			t.parkTimer = nil
		}
		return
	}
	if t.parkWindow > 0 && t.parkReader != nil && t.parkTimer == nil {
		timer := &parkTimer{seq: t.outputSeq}
		timer.timer = time.AfterFunc(t.parkWindow, func() { t.parkTimerFired(timer) })
		t.parkTimer = timer
	}
}

func (t *Terminal) parkTimerFired(timer *parkTimer) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if timer != t.parkTimer {
		return
	}
	t.parkTimer = nil
	if t.pauseTimer != nil || timer.seq != t.outputSeq {
		t.armParkTimerLocked()
		return
	}
	t.parkReader()
}
