package portscan

import (
	"context"
	"slices"
	"time"
)

type Change[K comparable] struct {
	Key        K
	Listeners  []Listener
	Unreadable []int
}

type PollResult[K comparable] struct {
	Changes      []Change[K]
	ReadTime     time.Duration
	NumListeners int
}

type Tracker[K comparable] struct {
	keys    []K
	targets map[K]Target
	t       scanTracker[K]
}

type scanTracker[K comparable] struct {
	scanner Scanner
	results map[K]Result
}

func (t *Tracker[K]) Add(key K, target Target) error {
	if err := target.validate(); err != nil {
		return err
	}
	t.Remove(key)
	if t.targets == nil {
		t.targets = make(map[K]Target)
	}
	t.keys = append(t.keys, key)
	t.targets[key] = target
	return nil
}

func (t *Tracker[K]) Remove(key K) {
	if _, ok := t.targets[key]; !ok {
		return
	}
	i := slices.Index(t.keys, key)
	t.keys = slices.Delete(t.keys, i, i+1)
	delete(t.targets, key)
	t.t.remove(key)
}

func (t *scanTracker[K]) remove(key K) { delete(t.results, key) }

func (t *Tracker[K]) Len() int { return len(t.keys) }

func (t *Tracker[K]) Listeners(key K) []Listener { return slices.Clone(t.t.results[key].Listeners) }

func (t *Tracker[K]) Poll(ctx context.Context, hints []K) PollResult[K] {
	keys := t.keys
	if len(hints) != 0 {
		keys = nil
		seen := make(map[K]bool)
		for _, key := range hints {
			if _, ok := t.targets[key]; ok && !seen[key] {
				seen[key] = true
				keys = append(keys, key)
			}
		}
	}
	targets := make([]Target, len(keys))
	for i, key := range keys {
		targets[i] = t.targets[key]
	}
	return t.t.poll(ctx, keys, targets)
}

func (t *scanTracker[K]) poll(ctx context.Context, keys []K, targets []Target) PollResult[K] {
	start := time.Now()
	results := t.scanner.Scan(ctx, targets)
	out := PollResult[K]{ReadTime: time.Since(start)}
	if t.results == nil {
		t.results = make(map[K]Result)
	}
	for i, result := range results {
		key := keys[i]
		prev, exists := t.results[key]
		out.NumListeners += len(result.Listeners)
		if result.Err != nil {
			continue
		}
		t.results[key] = result
		if !exists || !slices.Equal(prev.Listeners, result.Listeners) || !slices.Equal(prev.Unreadable, result.Unreadable) {
			out.Changes = append(out.Changes, Change[K]{key, slices.Clone(result.Listeners), slices.Clone(result.Unreadable)})
		}
	}
	return out
}

func (t *Tracker[K]) Close() { *t = Tracker[K]{} }
