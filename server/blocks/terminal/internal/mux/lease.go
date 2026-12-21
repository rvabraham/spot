package mux

import "errors"

var errInvalidLeaseCapacity = errors.New("terminal lease retention must be positive")

type Lease struct {
	t                       *Terminal
	nonce                   uint64
	cancel                  func()
	changed                 chan struct{}
	prefix, ring            []byte
	start, end, sent, floor uint64
	finished                bool
}

func (t *Terminal) RegisterLease(nonce uint64, resize ResizeAPC, capacity int, cancel func()) (*Lease, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if capacity <= 0 {
		return nil, errInvalidLeaseCapacity
	}
	prefix, err := t.bootstrapLocked(nonce, resize)
	if err != nil {
		return nil, err
	}
	l := &Lease{t: t, nonce: nonce, cancel: cancel, prefix: prefix, ring: make([]byte, capacity), changed: make(chan struct{}),
		start: uint64(len(prefix)), end: uint64(len(prefix)), finished: t.complete}
	if t.complete {
		l.append(t.exited.Encode(nil, nonce))
	}
	t.leases[l] = struct{}{}
	t.stampActivityLocked()
	return l, nil
}

func (l *Lease) append(data []byte) {
	l.prefix, l.start, l.end = AppendReplay(l.ring, l.prefix, data, l.start, l.end)
	close(l.changed)
	l.changed = make(chan struct{})
}

func (l *Lease) Chunk(offset uint64, limit int) (data []byte, wait <-chan struct{}, gap, finished bool) {
	l.t.mu.Lock()
	defer l.t.mu.Unlock()
	if offset == l.end {
		return nil, l.changed, false, l.finished
	}
	data, gap = ReplayChunk(l.ring, l.prefix, offset, l.start, l.end, limit)
	return data, nil, gap, false
}

func (l *Lease) MarkSent(offset uint64) {
	l.t.mu.Lock()
	defer l.t.mu.Unlock()
	l.sent = max(l.sent, offset)
}

func (l *Lease) SealCatchup() {
	l.t.mu.Lock()
	defer l.t.mu.Unlock()
	l.floor = l.sent
}

func (l *Lease) ResumeOffset(offset uint64) (gap, future bool) {
	l.t.mu.Lock()
	defer l.t.mu.Unlock()
	return offset < l.floor || (offset >= uint64(len(l.prefix)) && offset < l.start), offset > l.sent
}

func (l *Lease) Remove() {
	l.t.mu.Lock()
	defer l.t.mu.Unlock()
	delete(l.t.leases, l)
	l.t.stampActivityLocked()
}

func (t *Terminal) CancelLeases() {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.cancelLeasesLocked()
}

func (t *Terminal) cancelLeasesLocked() {
	for l := range t.leases {
		delete(t.leases, l)
		l.cancel()
	}
}

func (t *Terminal) PublishBytes(p []byte) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if !t.closed && !t.complete {
		t.enqueueBytesLocked(p)
	}
}

func (t *Terminal) PublishResize(r ResizeAPC) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if !t.closed && !t.complete {
		t.enqueueEncodableLocked(r)
	}
}
