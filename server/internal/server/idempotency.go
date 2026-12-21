package server

import (
	"bytes"
	"container/list"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sync"
	"time"
)

type idempotencyID struct {
	principal, method, key string
}

type idempotencyEntry struct {
	id      idempotencyID
	done    chan struct{}
	result  any
	expires time.Time
}

type idempotencyCache struct {
	mu       sync.Mutex
	lifetime time.Duration
	max      int
	entries  map[idempotencyID]*idempotencyEntry
	order    list.List
}

func (c *idempotencyCache) do(ctx context.Context, id idempotencyID, call func() (any, error)) (any, bool, error) {
	for {
		if err := ctx.Err(); err != nil {
			return nil, false, err
		}
		c.mu.Lock()
		c.pruneLocked(time.Now())
		entry := c.entries[id]
		if entry == nil {
			entry = &idempotencyEntry{id: id, done: make(chan struct{})}
			if c.entries == nil {
				c.entries = make(map[idempotencyID]*idempotencyEntry)
			}
			c.entries[id] = entry
			c.mu.Unlock()
			result, err := c.run(entry, call)
			return result, false, err
		}
		if !entry.expires.IsZero() {
			result := entry.result
			c.mu.Unlock()
			return result, true, nil
		}
		c.mu.Unlock()
		select {
		case <-ctx.Done():
			return nil, false, ctx.Err()
		case <-entry.done:
		}
	}
}

func (c *idempotencyCache) run(entry *idempotencyEntry, call func() (any, error)) (result any, err error) {
	ok := false
	defer func() {
		c.mu.Lock()
		defer c.mu.Unlock()
		defer close(entry.done)
		if !ok {
			delete(c.entries, entry.id)
			return
		}
		entry.result = result
		entry.expires = time.Now().Add(c.lifetime)
		c.order.PushBack(entry)
		for c.order.Len() > max(c.max, 0) {
			first := c.order.Front()
			c.order.Remove(first)
			delete(c.entries, first.Value.(*idempotencyEntry).id)
		}
	}()
	result, err = call()
	ok = err == nil
	return
}

func (c *idempotencyCache) pruneLocked(now time.Time) {
	for first := c.order.Front(); first != nil; first = c.order.Front() {
		entry := first.Value.(*idempotencyEntry)
		if now.Before(entry.expires) {
			return
		}
		c.order.Remove(first)
		delete(c.entries, entry.id)
	}
}

func (c *idempotencyCache) len() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return len(c.entries)
}

// ? Decode with encoding/json rather than the native jsontext value API.
func requestIdempotencyKey(payload json.RawMessage) (string, error) {
	const field, limit = "idempotency_key", 128
	var fields map[string]json.RawMessage
	if len(payload) != 0 {
		if err := json.Unmarshal(payload, &fields); err != nil {
			return "", err
		}
	}
	raw := fields[field]
	if len(raw) == 0 || bytes.Equal(raw, []byte("null")) {
		return "", nil
	}
	var key string
	if err := json.Unmarshal(raw, &key); err != nil {
		return "", fmt.Errorf("%s must be a string", field)
	}
	if len(key) > limit {
		return "", fmt.Errorf("%s is %d bytes, and the limit is %d", field, len(key), limit)
	}
	return key, nil
}

type idempotentHandler struct {
	method string
	next   apiHandler
	cache  *idempotencyCache
}

func (h *idempotentHandler) MethodDesc() HelpMethod { return methodDescription(h.method, false) }

func (h *idempotentHandler) ServeAPI(ctx context.Context, payload json.RawMessage) (any, error) {
	key, err := requestIdempotencyKey(bytes.TrimSpace(payload))
	if err != nil {
		return nil, fmt.Errorf("bad_request: %w", err)
	}
	if key == "" {
		return h.next(ctx, payload)
	}
	principal := idempotencyPrincipal(ctx)
	if principal == "" {
		return nil, errors.New("not_supported: session creation retry keys require a stream")
	}
	value, _, err := h.cache.do(ctx, idempotencyID{principal: principal, method: h.method, key: key}, func() (any, error) {
		return h.next(ctx, payload)
	})
	return value, err
}

// ? Scope retries to the fixture connection identity; display claims are not unique.
func idempotencyPrincipal(ctx context.Context) string {
	principal, ok := ctx.Value(streamPrincipalKey{}).(StreamPrincipal)
	if !ok || principal.ClientID == "" {
		return ""
	}
	id := principal.Identity
	return fmt.Sprintf("%t:%q:%q:%q:%q", principal.Local, id.Kind, id.Transport, id.Display, principal.ClientID)
}
