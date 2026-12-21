package parzlib

import (
	"compress/flate"
	"encoding/binary"
	"hash/adler32"
	"runtime"
	"sync"
)

type appendWriter struct{ buf []byte }

func (w *appendWriter) Write(p []byte) (int, error) {
	w.buf = append(w.buf, p...)
	return len(p), nil
}

type segment struct {
	out    appendWriter
	writer *flate.Writer
	sum    uint32
	n      int
	err    error
}

type Encoder struct {
	level        int
	segmentBytes int
	maxSegments  int
	segments     []*segment
	wg           sync.WaitGroup
	started      int
	src          []byte
	active       bool
}

func New(level, segmentBytes, maxSegments int) *Encoder {
	return &Encoder{level: level, segmentBytes: segmentBytes, maxSegments: maxSegments}
}

func (e *Encoder) Start(src []byte) {
	if e.active {
		panic("parzlib: Finish must precede Start")
	}
	e.active, e.src = true, src
	size, limit := e.segmentBytes, e.maxSegments
	if size <= 0 {
		size = 1 << 20
	}
	cpus := runtime.GOMAXPROCS(0)
	if limit <= 0 {
		limit = cpus
	}
	n := min(cpus, limit, len(src)/size)
	if n < 2 {
		return
	}
	size = 1 + (len(src)-1)/n
	for len(e.segments) < n {
		e.segments = append(e.segments, &segment{})
	}
	e.started = n
	e.wg.Add(n)
	for i := 0; i < n; i++ {
		lo, hi := min(len(src), i*size), min(len(src), (i+1)*size)
		go func() {
			defer e.wg.Done()
			e.compress(e.segments[i], src[lo:hi], i == n-1)
		}()
	}
}

func (e *Encoder) Finish(dst []byte) ([]byte, error) {
	if !e.active {
		e.Start(nil)
	}
	n := e.started
	if n == 0 {
		if len(e.segments) == 0 {
			e.segments = append(e.segments, &segment{})
		}
		e.compress(e.segments[0], e.src, true)
		n = 1
	} else {
		e.wg.Wait()
	}
	segments := e.segments[:n]
	e.started = 0
	e.active, e.src = false, nil
	for _, seg := range segments {
		if seg.err != nil {
			return dst, seg.err
		}
	}
	const mod = 65521
	var a, b uint32 = 1, 0
	cmf := uint16(0x7800)
	switch {
	case e.level < 2 && e.level >= 0:
	case e.level >= 2 && e.level <= 5:
		cmf |= 0x40
	case e.level == flate.DefaultCompression || e.level == 6:
		cmf |= 0x80
	default:
		cmf |= 0xc0
	}
	dst = binary.BigEndian.AppendUint16(dst, cmf+31-cmf%31)
	for _, seg := range segments {
		dst = append(dst, seg.out.buf...)
		b = (b + (seg.sum >> 16) + ((a+mod-1)%mod)*uint32(seg.n%mod)) % mod
		a = (a + (seg.sum & 0xffff) + mod - 1) % mod
	}
	return binary.BigEndian.AppendUint32(dst, b<<16|a), nil
}

func (e *Encoder) Append(dst, src []byte) ([]byte, error) {
	e.Start(src)
	return e.Finish(dst)
}

func (e *Encoder) compress(s *segment, src []byte, final bool) {
	s.out.buf = s.out.buf[:0]
	s.err = nil
	if s.writer == nil {
		s.writer, s.err = flate.NewWriter(&s.out, e.level)
		if s.err != nil {
			return
		}
	} else {
		s.writer.Reset(&s.out)
	}
	if _, s.err = s.writer.Write(src); s.err == nil {
		if final {
			s.err = s.writer.Close()
		} else {
			s.err = s.writer.Flush()
		}
	}
	s.sum, s.n = adler32Checksum(src), len(src)
}

func adler32Checksum(p []byte) uint32 { return adler32.Checksum(p) }
