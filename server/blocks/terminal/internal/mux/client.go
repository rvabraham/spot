package mux

import (
	"errors"
	"io"
	"log/slog"
	"sync"
	"time"
)

var errClosed = errors.New("terminal closed")
var errStalled = errors.New("terminal client backlog stalled")

type Terminal struct {
	mu                    sync.Mutex
	ready                 *sync.Cond
	clients               map[*Client]struct{}
	leases                map[*Lease]struct{}
	chunks                chunkPool
	closed                bool
	closeOnce             sync.Once
	maxClientBacklogBytes int
	stalledClientTimeout  time.Duration
	pauseTimer            *pauseTimer
	snapshot              func() ([]byte, error)
	graphics              GraphicsOutput
	vtWrite               func([]byte)
	vtWriteUntil          func([]byte, Boundary) (int, Boundary, byte)
	observeOutput         func([]byte)
	kittyPrefix           byte
	kittyImage            func(uint32) bool
	guard                 func(func())
	atGround              func() bool
	pendingGround         []Mutation
	groundTimer           *groundTimer
	suspender             Suspender
	suspended             *suspendedSnapshot
	idleThreshold         time.Duration
	idleTimer             *idleTimer
	lastActivity          time.Time
	suspendDir            string
	logger                *slog.Logger
	child                 Child
	done                  chan struct{}
	complete              bool
	exited                ChildExitedAPC
	exitCallback          func(ChildExitedAPC)
	outputBurstCallback   func(*Terminal)
	pendingOutput         *outputChunk
	readChunk             *outputChunk
	reading               bool
	parkWindow            time.Duration
	parkReader            func()
	parkTimer             *parkTimer
	outputSeq             uint64
	compression           compression
}

type Option func(*Terminal)

func WithVT(write func([]byte), ground func() bool) Option {
	return func(t *Terminal) { t.vtWrite, t.atGround = write, ground }
}

func WithVTBoundaries(write func([]byte, Boundary) (int, Boundary, byte), observe func([]byte)) Option {
	return func(t *Terminal) { t.vtWriteUntil, t.observeOutput = write, observe }
}

func WithKittyImages(lookup func(uint32) bool) Option {
	return func(t *Terminal) { t.kittyImage = lookup }
}

func WithGuard(guard func(func())) Option {
	return func(t *Terminal) { t.guard = guard }
}

func (t *Terminal) guarded(fn func()) {
	if t.guard == nil {
		fn()
	} else {
		t.guard(fn)
	}
}

func WithMaxClientBacklogBytes(bytes int) Option {
	return func(t *Terminal) { t.maxClientBacklogBytes = bytes }
}

func WithStalledClientTimeout(timeout time.Duration) Option {
	return func(t *Terminal) { t.stalledClientTimeout = timeout }
}

func New(snapshot func() ([]byte, error), options ...Option) *Terminal {
	t := &Terminal{
		clients: make(map[*Client]struct{}), snapshot: snapshot,
		leases:                make(map[*Lease]struct{}),
		done:                  make(chan struct{}),
		maxClientBacklogBytes: 256 << 20, stalledClientTimeout: 192 * time.Second,
	}
	t.ready = sync.NewCond(&t.mu)
	for _, option := range options {
		option(t)
	}
	t.mu.Lock()
	t.stampActivityLocked()
	t.armParkTimerLocked()
	t.mu.Unlock()
	return t
}

type Client struct {
	t         *Terminal
	w         io.WriteCloser
	nonce     uint64
	bootstrap []byte
	pending   chunkQueue
	done      chan struct{}
	closed    bool
	err       error
}

func terminalSnapshot(snapshot func() ([]byte, error), limit int) ([]byte, error) {
	if snapshot == nil {
		return nil, nil
	}
	p, err := snapshot()
	if err != nil {
		return nil, err
	}
	if limit > 0 && len(p) > limit {
		return nil, errors.New("terminal snapshot exceeds limit")
	}
	return p, nil
}

func (t *Terminal) snapshotLocked() ([]byte, error) {
	return terminalSnapshot(t.snapshot, 320<<20)
}

func (t *Terminal) RegisterClient(w io.WriteCloser, nonce uint64) (*Client, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	c, err := t.registerLocked(w, nonce)
	if err == nil {
		go c.writeLoop()
	}
	return c, err
}

func (t *Terminal) registerLocked(w io.WriteCloser, nonce uint64) (*Client, error) {
	bootstrap, err := t.bootstrapLocked(nonce, ResizeAPC{})
	if err != nil {
		return nil, err
	}
	c := &Client{t: t, w: w, nonce: nonce, bootstrap: bootstrap, done: make(chan struct{})}
	if t.complete {
		c.bootstrap = t.exited.Encode(c.bootstrap, nonce)
	}
	t.clients[c] = struct{}{}
	t.stampActivityLocked()
	return c, nil
}

func (t *Terminal) bootstrapLocked(nonce uint64, resize ResizeAPC) ([]byte, error) {
	if t.closed {
		return nil, errClosed
	}
	if err := t.restoreLocked(); err != nil {
		return nil, err
	}
	t.flushPendingLocked()
	prefix, err := t.snapshotLocked()
	if err != nil {
		return nil, err
	}
	if resize.Cols != 0 {
		prefix = resize.Encode(prefix, nonce)
	}
	return prefix, nil
}

func (c *Client) Done() <-chan struct{} { return c.done }

func (c *Client) Err() error {
	c.t.mu.Lock()
	defer c.t.mu.Unlock()
	return c.err
}

func (c *Client) Close() {
	func() {
		c.t.mu.Lock()
		defer c.t.mu.Unlock()
		c.closeLocked(nil)
	}()
	_ = c.w.Close()
}

func (c *Client) closeLocked(err error) {
	if c.closed {
		return
	}
	c.closed, c.err = true, err
	delete(c.t.clients, c)
	c.pending.clear(&c.t.chunks)
	c.t.stampActivityLocked()
	c.t.resumeOutputIfCaughtUpLocked()
	c.t.ready.Broadcast()
}

func (c *Client) writeLoop() {
	defer close(c.done)
	defer c.w.Close()
	t := c.t
	t.mu.Lock()
	if c.closed {
		t.mu.Unlock()
		return
	}
	bootstrap := c.bootstrap
	c.bootstrap = nil
	t.mu.Unlock()
	e := writeAll(c.w, bootstrap)
	var encoded []byte
	t.mu.Lock()
	defer t.mu.Unlock()
	for e == nil && !c.closed {
		next := c.pending.pop()
		if next == nil {
			if t.complete {
				break
			}
			t.ready.Wait()
			continue
		}
		encoded = next.Encode(encoded[:0], c.nonce)
		t.chunks.release(next)
		t.resumeOutputIfCaughtUpLocked()
		t.mu.Unlock()
		e = writeAll(c.w, encoded)
		t.mu.Lock()
	}
	c.closeLocked(e)
}

func writeAll(w io.Writer, p []byte) error {
	for len(p) != 0 {
		n, err := w.Write(p)
		if err != nil {
			return err
		}
		if n <= 0 || n > len(p) {
			return io.ErrShortWrite
		}
		p = p[n:]
	}
	return nil
}

func (t *Terminal) Write(p []byte) (int, error) {
	return t.processOutput(p, nil)
}

func (t *Terminal) WritePTY(p []byte, reply func([]byte)) (int, error) {
	return t.processOutput(p, reply)
}

func (t *Terminal) processOutput(p []byte, reply func([]byte)) (int, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	for t.pauseTimer != nil && !t.closed && !t.complete {
		t.ready.Wait()
	}
	if t.closed || t.complete {
		return 0, errClosed
	}
	if err := t.restoreLocked(); err != nil {
		return 0, err
	}
	t.stampActivityLocked()
	t.outputSeq++
	var err error
	if t.vtWriteUntil != nil {
		err = t.writeOutputLocked(p, reply)
	} else if reply == nil {
		err = t.writeVTLocked(p)
	} else {
		t.graphics.Write(p, func(data []byte) {
			err = errors.Join(err, t.writeVTLocked(data))
		}, reply)
	}
	t.flushPendingLocked()
	t.armParkTimerLocked()
	t.armCompressTimerLocked()
	return len(p), err
}

func (t *Terminal) enqueueBytesLocked(p []byte) {
	if len(p) > 0 && len(t.clients)+len(t.leases) != 0 {
		t.fanoutLocked(t.chunks.acquire(p))
	}
}

func (t *Terminal) enqueueEncodableLocked(event chunkEncodable) {
	if len(t.clients)+len(t.leases) != 0 {
		t.fanoutLocked(&outputChunk{encodable: event, refs: 1, class: -1})
	}
}

func (t *Terminal) fanoutLocked(c *outputChunk) {
	for lease := range t.leases {
		if c.encodable == nil {
			lease.append(c.data)
		} else {
			lease.append(c.Encode(nil, lease.nonce))
		}
	}
	for client := range t.clients {
		client.pending.push(c)
	}
	t.chunks.release(c)
	if t.checkPausedClientsBehindLocked() {
		t.pauseOutputLocked()
	}
	t.signalWokenLocked()
}

func (t *Terminal) signalWokenLocked() { t.ready.Broadcast() }

func (t *Terminal) Close() {
	t.closeOnce.Do(t.close)
}

func (t *Terminal) close() {
	t.mu.Lock()
	t.closed = true
	t.cancelLeasesLocked()
	if t.compression.timer != nil {
		t.compression.timer.timer.Stop()
		t.compression.timer = nil
	}
	if !t.complete {
		t.completeOutput(ChildExitedAPC{ExitCode: -1})
	}
	t.armParkTimerLocked()
	t.armIdleTimerLocked()
	t.discardSnapshotLocked()
	t.takePendingGroundMutationsLocked()
	clients := t.closeClientsLocked()
	t.endPauseLocked()
	t.chunks = chunkPool{}
	t.mu.Unlock()
	for _, c := range clients {
		_ = c.w.Close()
	}
}

func (t *Terminal) closeClientsLocked() []*Client {
	clients := make([]*Client, 0, len(t.clients))
	for c := range t.clients {
		c.closeLocked(errClosed)
		clients = append(clients, c)
	}
	return clients
}

func (t *Terminal) clientBehind(c *Client) bool {
	return t.maxClientBacklogBytes > 0 && c.pending.dataBytesBudget > t.maxClientBacklogBytes
}

func (t *Terminal) checkPausedClientsBehindLocked() bool {
	for c := range t.clients {
		if t.clientBehind(c) {
			return true
		}
	}
	return false
}

func (t *Terminal) pauseOutputLocked() {
	if t.pauseTimer == nil {
		t.armPauseTimerLocked()
	}
}

func (t *Terminal) armPauseTimerLocked() {
	timer := new(pauseTimer)
	timer.timer = time.AfterFunc(t.stalledClientTimeout, func() { t.pauseTimerFired(timer) })
	t.pauseTimer = timer
}

type pauseTimer struct{ timer *time.Timer }

func (t *Terminal) resumeOutputIfCaughtUpLocked() {
	if t.pauseTimer != nil && !t.checkPausedClientsBehindLocked() {
		t.resumeOutputLocked()
	}
}

func (t *Terminal) resumeOutputLocked() {
	t.endPauseLocked()
	t.ready.Broadcast()
}

func (t *Terminal) endPauseLocked() {
	if t.pauseTimer != nil {
		t.pauseTimer.timer.Stop()
		t.pauseTimer = nil
	}
}

func (t *Terminal) pauseTimerFired(timer *pauseTimer) {
	t.mu.Lock()
	if timer != t.pauseTimer {
		t.mu.Unlock()
		return
	}
	var stalled []*Client
	for c := range t.clients {
		if t.clientBehind(c) {
			c.closeLocked(errStalled)
			stalled = append(stalled, c)
		}
	}
	t.resumeOutputLocked()
	t.mu.Unlock()
	for _, c := range stalled {
		_ = c.w.Close()
	}
}
