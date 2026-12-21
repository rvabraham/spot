package mux

func AppendReplay(ring, prefix, data []byte, start, end uint64) ([]byte, uint64, uint64) {
	if len(data) > len(ring) {
		skip := len(data) - len(ring)
		end += uint64(skip)
		data = data[skip:]
	}
	for len(data) != 0 {
		at := int(end % uint64(len(ring)))
		n := copy(ring[at:], data)
		end += uint64(n)
		data = data[n:]
	}
	if end-start > uint64(len(ring)) {
		start = end - uint64(len(ring))
		prefix = nil
	}
	return prefix, start, end
}

func ReplayChunk(ring, prefix []byte, offset, start, end uint64, limit int) ([]byte, bool) {
	if offset < uint64(len(prefix)) {
		return prefix[offset:min(offset+uint64(limit), uint64(len(prefix)))], false
	}
	if offset < start || offset > end {
		return nil, true
	}
	if offset == end {
		return nil, false
	}
	at := int(offset % uint64(len(ring)))
	n := min(int(end-offset), len(ring)-at, limit)
	return append([]byte(nil), ring[at:at+n]...), false
}
