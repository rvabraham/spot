package control

import "sync"

type heldRequest struct {
	counted bool
	bytes   int
}

type inflightRequests struct {
	maxCount, maxBytes int
	wake               chan struct{}
	mu                 sync.Mutex
	ids                map[string]heldRequest
	count, bytes       int
	waiting            bool
}

func (r *inflightRequests) reserve(id string, size int, counted bool) (reserved, overLimit bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if _, exists := r.ids[id]; exists {
		return false, false
	}
	if r.ids == nil {
		r.ids = make(map[string]heldRequest)
	}
	if !counted {
		r.ids[id] = heldRequest{}
		return true, false
	}
	r.ids[id] = heldRequest{counted: true, bytes: size}
	r.count++
	r.bytes += size
	return true, !r.withinLimit()
}

func (r *inflightRequests) withinLimit() bool {
	return r.count <= r.maxCount && (r.count <= 1 || r.bytes <= r.maxBytes)
}

func (r *inflightRequests) hasRoom() bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.waiting = !r.withinLimit()
	return !r.waiting
}

func (r *inflightRequests) empty() bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return len(r.ids) == 0
}

func (r *inflightRequests) holdResponse(id string, size int) {
	r.mu.Lock()
	defer r.mu.Unlock()
	held := r.ids[id]
	if held.counted {
		held.bytes += size
		r.ids[id] = held
		r.bytes += size
	}
}

func (r *inflightRequests) release(id string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	held := r.ids[id]
	delete(r.ids, id)
	if held.counted {
		r.uncharge(held)
	}
}

func (r *inflightRequests) uncharge(held heldRequest) {
	r.count--
	r.bytes -= held.bytes
	if r.waiting {
		select {
		case r.wake <- struct{}{}:
		default:
		}
	}
}

func (r *inflightRequests) StartWait(id string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	held := r.ids[id]
	if !held.counted {
		return false
	}
	r.uncharge(held)
	r.ids[id] = heldRequest{}
	return true
}

func (r *inflightRequests) EndWait(id string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if held, exists := r.ids[id]; exists && !held.counted {
		r.ids[id] = heldRequest{counted: true}
		r.count++
	}
}

func (r *inflightRequests) details() map[string]int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return map[string]int{
		"in_flight": r.count, "in_flight_bytes": r.bytes,
		"max_in_flight": r.maxCount, "max_bytes": r.maxBytes,
	}
}
