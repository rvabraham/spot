package dataspool

import (
	"bytes"
	"crypto/rand"
	"errors"
	"fmt"
	"io"
	"path/filepath"
	"slices"
	"sync"
	"time"

	"github.com/rvabraham/spot/server/blocks/terminal/internal/sealfile"
)

var ErrNotFound = errors.New("blob not found")

type Blob struct {
	ID   uint64
	Size int64
	Kind string
}

type Chunk struct {
	Blob Blob
	Data []byte
	EOF  bool
}

type Config struct {
	Dir      string
	Key      sealfile.Key
	TTL      time.Duration
	MaxBlobs int
	MaxBytes int64
	Now      func() time.Time
}

type Spool struct {
	cfg    Config
	prefix string
	mu     sync.Mutex
	closed bool
	nextID uint64
	blobs  []*blob
	total  int64
}

type blob struct {
	info       Blob
	path       string
	data       []byte
	deadline   time.Time
	timer      *time.Timer
	reader     io.ReadCloser
	pos        int64
	last       []byte
	lastOffset int64
}

func New(cfg Config) *Spool {
	if cfg.TTL <= 0 {
		cfg.TTL = time.Minute
	}
	if cfg.MaxBlobs <= 0 {
		cfg.MaxBlobs = 4
	}
	if cfg.MaxBytes <= 0 {
		cfg.MaxBytes = 16 << 20
	}
	if cfg.Now == nil {
		cfg.Now = time.Now
	}
	var prefix [8]byte
	if _, err := rand.Read(prefix[:]); err != nil {
		panic(err)
	}
	return &Spool{cfg: cfg, prefix: fmt.Sprintf("%x", prefix)}
}

func (s *Spool) Put(kind string, src io.Reader) (Blob, error) {
	return s.PutAt(kind, src, s.cfg.Now())
}

func (s *Spool) PutAt(kind string, src io.Reader, now time.Time) (Blob, error) {
	return s.PutWithTTL(kind, src, now, s.cfg.TTL)
}

func (s *Spool) PutWithTTL(kind string, src io.Reader, now time.Time, ttl time.Duration) (Blob, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return Blob{}, errors.New("spool closed")
	}
	s.expireLocked()
	s.nextID++
	b := &blob{info: Blob{ID: s.nextID, Kind: kind}}
	lr := &io.LimitedReader{R: src, N: s.cfg.MaxBytes}
	if s.cfg.Dir == "" {
		data, err := io.ReadAll(lr)
		if err != nil {
			return Blob{}, err
		}
		b.data, b.info.Size = data, int64(len(data))
	} else if err := s.seal(b, lr); err != nil {
		return Blob{}, err
	}
	if lr.N == 0 {
		var probe [1]byte
		n, err := io.ReadFull(src, probe[:])
		if n != 0 || err != io.EOF {
			b.release()
			if n != 0 {
				return Blob{}, errors.New("blob exceeds spool capacity")
			}
			return Blob{}, err
		}
	}
	for len(s.blobs) >= s.cfg.MaxBlobs || b.info.Size > s.cfg.MaxBytes-s.total {
		s.removeLocked(0)
	}
	b.deadline = now.Add(ttl)
	b.timer = time.AfterFunc(b.deadline.Sub(s.cfg.Now()), func() { s.expireBlob(b) })
	s.blobs = append(s.blobs, b)
	s.total += b.info.Size
	return b.info, nil
}

func (s *Spool) PutBytes(kind string, data []byte) (Blob, error) {
	return s.Put(kind, bytes.NewReader(data))
}

func (s *Spool) seal(b *blob, src io.Reader) error {
	path := filepath.Join(s.cfg.Dir, fmt.Sprintf("%s-%d.seal", s.prefix, b.info.ID))
	err := sealfile.WriteSealed(path, s.cfg.Key, func(w io.Writer) error {
		n, err := io.Copy(w, src)
		b.info.Size = n
		return err
	})
	if err == nil {
		b.path = path
	}
	return err
}

func (s *Spool) ReadChunk(id uint64, offset, size int64) (Chunk, error) {
	if offset < 0 || size < 0 {
		return Chunk{}, errors.New("invalid blob range")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.expireLocked()
	b := s.findLocked(id)
	if b == nil {
		return Chunk{}, ErrNotFound
	}
	return s.readLocked(b, offset, size)
}

func (s *Spool) readLocked(b *blob, offset, size int64) (Chunk, error) {
	out := Chunk{Blob: b.info}
	if offset >= b.info.Size {
		out.EOF = true
		return out, nil
	}
	size = min(size, b.info.Size-offset)
	out.EOF = offset+size == b.info.Size
	if b.path == "" {
		out.Data = bytes.Clone(b.data[offset : offset+size])
		return out, nil
	}
	if size == 0 {
		return out, nil
	}
	if offset >= b.lastOffset && offset-b.lastOffset <= int64(len(b.last))-size {
		start := offset - b.lastOffset
		out.Data = bytes.Clone(b.last[start : start+size])
		return out, nil
	}
	if b.reader == nil || b.pos != offset {
		if err := s.reopen(b, offset); err != nil {
			return Chunk{}, err
		}
	}
	out.Data = make([]byte, size)
	n, err := io.ReadFull(b.reader, out.Data)
	b.pos += int64(n)
	if err != nil {
		return Chunk{}, err
	}
	b.last, b.lastOffset = bytes.Clone(out.Data), offset
	return out, nil
}

func (s *Spool) reopen(b *blob, offset int64) error {
	if b.reader != nil {
		b.reader.Close()
		b.reader = nil
	}
	r, err := sealfile.OpenFile(b.path, s.cfg.Key)
	if err != nil {
		return err
	}
	if _, err := io.CopyN(io.Discard, r, offset); err != nil {
		r.Close()
		return err
	}
	b.reader, b.pos = r, offset
	return nil
}

func (s *Spool) Newest(kind string) (Blob, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.expireLocked()
	for i := len(s.blobs) - 1; i >= 0; i-- {
		if b := s.blobs[i]; kind == "" || b.info.Kind == kind {
			return b.info, true
		}
	}
	return Blob{}, false
}

func (s *Spool) Close() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.closed = true
	s.releaseAll()
}

func (s *Spool) findLocked(id uint64) *blob {
	if id == 0 && len(s.blobs) > 0 {
		return s.blobs[len(s.blobs)-1]
	}
	i, found := slices.BinarySearchFunc(s.blobs, id, compareID)
	if !found {
		return nil
	}
	return s.blobs[i]
}

func (s *Spool) expireLocked() {
	now := s.cfg.Now()
	for i := len(s.blobs) - 1; i >= 0; i-- {
		if !now.Before(s.blobs[i].deadline) {
			s.removeLocked(i)
		}
	}
}

func (s *Spool) expireBlob(b *blob) {
	s.mu.Lock()
	defer s.mu.Unlock()
	i, found := slices.BinarySearchFunc(s.blobs, b.info.ID, compareID)
	if found {
		s.removeLocked(i)
	}
}

func (s *Spool) removeLocked(i int) {
	b := s.blobs[i]
	s.blobs = slices.Delete(s.blobs, i, i+1)
	s.total -= b.info.Size
	b.release()
}

func (s *Spool) releaseAll() {
	for _, b := range s.blobs {
		b.release()
	}
	s.blobs, s.total = nil, 0
}

func (b *blob) release() {
	if b.timer != nil {
		b.timer.Stop()
	}
	if b.reader != nil {
		b.reader.Close()
	}
	if b.path != "" {
		sealfile.Remove(b.path)
	}
	b.data = nil
}

func compareID(b *blob, id uint64) int {
	switch {
	case b.info.ID < id:
		return -1
	case b.info.ID > id:
		return 1
	default:
		return 0
	}
}
