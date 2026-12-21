package mux

import (
	"math/bits"
)

type chunkEncodable interface {
	Encode([]byte, uint64) []byte
	EncodedLenBudget() int
}

type outputBytes []byte

func (p outputBytes) Encode(dst []byte, _ uint64) []byte { return append(dst, p...) }
func (p outputBytes) EncodedLenBudget() int              { return len(p) }

type outputChunk struct {
	data      []byte
	refs      int
	class     int
	encodable chunkEncodable
}

func (c *outputChunk) Encode(dst []byte, nonce uint64) []byte {
	if c.encodable != nil {
		return c.encodable.Encode(dst, nonce)
	}
	return append(dst, c.data...)
}

func (c *outputChunk) EncodedLenBudget() int {
	if c.encodable != nil {
		return c.encodable.EncodedLenBudget()
	}
	return len(c.data)
}

type chunkPool struct {
	classes     [14][]*outputChunk
	cachedBytes int
}

func (p *chunkPool) acquire(data []byte) *outputChunk {
	c := p.acquireEmpty(len(data))
	copy(c.data, data)
	return c
}

func (p *chunkPool) acquireEmpty(n int) *outputChunk {
	class := max(0, bits.Len(uint(max(0, n-1)))-6)
	if class >= len(p.classes) {
		return &outputChunk{data: make([]byte, n), refs: 1, class: -1}
	}
	list := p.classes[class]
	if len(list) == 0 {
		return &outputChunk{data: make([]byte, n, 64<<class), refs: 1, class: class}
	}
	c := list[len(list)-1]
	list[len(list)-1] = nil
	p.classes[class] = list[:len(list)-1]
	p.cachedBytes -= cap(c.data)
	c.data, c.refs = c.data[:n], 1
	return c
}

func (p *chunkPool) release(c *outputChunk) {
	c.refs--
	if c.refs == 0 && c.class >= 0 && cap(c.data)+p.cachedBytes <= 1<<20 {
		c.encodable = nil
		p.cachedBytes += cap(c.data)
		p.classes[c.class] = append(p.classes[c.class], c)
	}
}

type chunkQueue struct {
	items           []*outputChunk
	start           int
	dataBytesBudget int
}

func (q *chunkQueue) push(c *outputChunk) {
	c.refs++
	q.items = append(q.items, c)
	q.dataBytesBudget += c.EncodedLenBudget()
}

func (q *chunkQueue) pop() *outputChunk {
	if q.start == len(q.items) {
		return nil
	}
	c := q.items[q.start]
	q.items[q.start] = nil
	q.start++
	q.dataBytesBudget -= c.EncodedLenBudget()
	if q.start == len(q.items) {
		q.items, q.start = q.items[:0], 0
	}
	return c
}

func (q *chunkQueue) clear(pool *chunkPool) {
	for c := q.pop(); c != nil; c = q.pop() {
		pool.release(c)
	}
	q.items = nil
}
