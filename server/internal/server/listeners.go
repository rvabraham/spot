package server

import "sync"

type listenerEntry struct {
	emit  func(event, *wireEvent)
	close func()
}

type listenerSet struct {
	mu      sync.Mutex
	closed  bool
	entries map[uint64]listenerEntry
	nextID  uint64
}

func (l *listenerSet) add(events chan<- event) func() {
	return l.addEntry(func(ev event, _ *wireEvent) {
		select {
		case events <- ev:
		default:
		}
	}, func() { close(events) })
}

func (l *listenerSet) addFunc(emit func(event, *wireEvent), close func()) func() {
	if close == nil {
		close = func() {}
	}
	return l.addEntry(emit, close)
}

// ? Fixture listener keys are local counters rather than UUIDs.
func (l *listenerSet) addEntry(emit func(event, *wireEvent), close func()) func() {
	l.mu.Lock()
	if l.closed {
		l.mu.Unlock()
		close()
		return func() {}
	}
	if l.entries == nil {
		l.entries = make(map[uint64]listenerEntry)
	}
	l.nextID++
	id := l.nextID
	l.entries[id] = listenerEntry{emit: emit, close: close}
	l.mu.Unlock()

	return func() {
		l.mu.Lock()
		defer l.mu.Unlock()
		delete(l.entries, id)
	}
}

func (l *listenerSet) emit(ev event, wire *wireEvent) {
	l.mu.Lock()
	defer l.mu.Unlock()
	for _, entry := range l.entries {
		entry.emit(ev, wire)
	}
}

func (l *listenerSet) close() {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.closed {
		return
	}
	l.closed = true
	for id, entry := range l.entries {
		entry.close()
		delete(l.entries, id)
	}
}
