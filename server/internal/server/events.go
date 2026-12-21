package server

import (
	"encoding/json"
	"errors"
	"slices"
	"sync"
)

type Event struct {
	Seq     uint64          `json:"seq"`
	Kind    string          `json:"kind"`
	Payload json.RawMessage `json:"payload"`
}

type subscription struct {
	kind   string
	events chan Event
}

// ? The clean bus drops slow subscriptions instead of delivering a partial sequence.
type EventBus struct {
	mu       sync.Mutex
	seq      uint64
	capacity int
	replay   []Event
	subs     map[*subscription]struct{}
}

var ErrReplayGap = errors.New("event replay is no longer available")

func NewEventBus(capacity int) *EventBus {
	return &EventBus{capacity: max(1, capacity), subs: make(map[*subscription]struct{})}
}

func (b *EventBus) Publish(kind string, payload any) (uint64, error) {
	data, err := json.Marshal(payload)
	if err != nil {
		return 0, err
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	b.seq++
	event := Event{Seq: b.seq, Kind: kind, Payload: data}
	if len(b.replay) == b.capacity {
		b.replay = slices.Delete(b.replay, 0, 1)
	}
	b.replay = append(b.replay, event)
	for sub := range b.subs {
		if sub.kind != "" && sub.kind != kind {
			continue
		}
		select {
		case sub.events <- copyEvent(event):
		default:
			delete(b.subs, sub)
			close(sub.events)
		}
	}
	return b.seq, nil
}

func copyEvent(event Event) Event { event.Payload = slices.Clone(event.Payload); return event }

func (b *EventBus) Subscribe(kind string, after uint64) (<-chan Event, func(), error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if after > b.seq || (len(b.replay) > 0 && after < b.replay[0].Seq-1) {
		return nil, nil, ErrReplayGap
	}
	events, cancel := b.subscribeLocked(kind, after)
	return events, cancel, nil
}

func (b *EventBus) SubscribeLive() (<-chan Event, func()) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.subscribeLocked("", b.seq)
}

func (b *EventBus) subscribeLocked(kind string, after uint64) (<-chan Event, func()) {
	sub := &subscription{kind: kind, events: make(chan Event, b.capacity+1)}
	for _, event := range b.replay {
		if event.Seq > after && (kind == "" || kind == event.Kind) {
			sub.events <- copyEvent(event)
		}
	}
	b.subs[sub] = struct{}{}
	return sub.events, func() {
		b.mu.Lock()
		defer b.mu.Unlock()
		if _, ok := b.subs[sub]; ok {
			delete(b.subs, sub)
			close(sub.events)
		}
	}
}
