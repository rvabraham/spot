package sealfile

import (
	"compress/gzip"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/binary"
	"errors"
	"io"
	"math"
	"os"
	"path/filepath"
)

const magic = "REXSEAL\x00"
const headerSize = 21
const chunkSize = 64 << 10

type Key [32]byte

func NewKey() (key Key) {
	if _, err := rand.Read(key[:]); err != nil {
		panic(err)
	}
	return key
}

func (Key) String() string { return "[redacted seal key]" }

func (Key) GoString() string { return "sealfile.Key{redacted}" }

func (k Key) aead() cipher.AEAD {
	block, err := aes.NewCipher(k[:])
	if err != nil {
		panic(err)
	}
	aead, err := cipher.NewGCM(block)
	if err != nil {
		panic(err)
	}
	return aead
}

func parseHeader(h []byte) (int, error) {
	if len(h) != headerSize || string(h[:8]) != magic || h[8] != 1 || h[9] != 1 {
		return 0, errors.New("invalid seal header")
	}
	size := binary.BigEndian.Uint32(h[17:])
	if size == 0 || size > 16<<20 {
		return 0, errors.New("invalid seal chunk size")
	}
	return int(size), nil
}

type chunkWriter struct {
	dst     io.Writer
	aead    cipher.AEAD
	header  []byte
	nonce   [12]byte
	counter uint32
	buf     []byte
	err     error
}

func newChunkWriter(dst io.Writer, aead cipher.AEAD, header []byte) *chunkWriter {
	w := &chunkWriter{dst: dst, aead: aead, header: header, buf: make([]byte, 0, chunkSize)}
	copy(w.nonce[:7], header[10:17])
	return w
}

func (w *chunkWriter) Write(p []byte) (int, error) {
	n := 0
	for len(p) != 0 && w.err == nil {
		m := min(cap(w.buf)-len(w.buf), len(p))
		w.buf = append(w.buf, p[:m]...)
		n += m
		p = p[m:]
		if len(w.buf) == cap(w.buf) {
			w.flush(false)
		}
	}
	return n, w.err
}

func (w *chunkWriter) flush(final bool) error {
	if w.err != nil {
		return w.err
	}
	if !final && w.counter == math.MaxUint32 {
		w.err = errors.New("seal chunk counter exhausted")
		return w.err
	}
	binary.BigEndian.PutUint32(w.nonce[7:11], w.counter)
	if final {
		w.nonce[11] = 1
	}
	data := w.aead.Seal(nil, w.nonce[:], w.buf, w.header)
	n, err := w.dst.Write(data)
	if err == nil && n != len(data) {
		err = io.ErrShortWrite
	}
	w.err = err
	w.buf = w.buf[:0]
	w.counter++
	return err
}

func (w *chunkWriter) Close() error { return w.flush(true) }

type chunkReader struct {
	src        io.Reader
	aead       cipher.AEAD
	header     []byte
	nonce      [12]byte
	counter    uint32
	ct, unread []byte
	done       bool
	err        error
}

func newChunkReader(src io.Reader, aead cipher.AEAD, h []byte, size int) *chunkReader {
	r := &chunkReader{src: src, aead: aead, header: h, ct: make([]byte, size+aead.Overhead())}
	copy(r.nonce[:7], h[10:17])
	return r
}

func (r *chunkReader) Read(p []byte) (int, error) {
	if len(p) == 0 {
		return 0, nil
	}
	if len(r.unread) == 0 && r.err == nil {
		r.err = r.next()
	}
	n := copy(p, r.unread)
	r.unread = r.unread[n:]
	return n, r.err
}

func (r *chunkReader) next() error {
	if r.done {
		return io.EOF
	}
	n, err := io.ReadFull(r.src, r.ct)
	switch err {
	case io.EOF:
		return io.ErrUnexpectedEOF
	case io.ErrUnexpectedEOF:
		if n < r.aead.Overhead() {
			return err
		}
		return r.open(r.ct[:n], true)
	case nil:
		if r.counter == math.MaxUint32 {
			return r.open(r.ct, true)
		}
		return r.open(r.ct, false)
	default:
		return err
	}
}

func (r *chunkReader) open(ct []byte, final bool) error {
	binary.BigEndian.PutUint32(r.nonce[7:11], r.counter)
	if final {
		r.nonce[11] = 1
	}
	pt, err := r.aead.Open(nil, r.nonce[:], ct, r.header)
	if err != nil {
		return err
	}
	r.unread, r.done = pt, final
	r.counter++
	if final && len(pt) == 0 {
		return io.EOF
	}
	return nil
}

type sealWriter struct {
	zw     *gzip.Writer
	cw     *chunkWriter
	closed bool
}

func Seal(dst io.Writer, key Key) (io.WriteCloser, error) {
	h := make([]byte, headerSize)
	copy(h, magic)
	h[8], h[9] = 1, 1
	if _, err := rand.Read(h[10:17]); err != nil {
		return nil, err
	}
	binary.BigEndian.PutUint32(h[17:], chunkSize)
	n, err := dst.Write(h)
	if err != nil {
		return nil, err
	}
	if n != len(h) {
		return nil, io.ErrShortWrite
	}
	cw := newChunkWriter(dst, key.aead(), h)
	zw, err := gzip.NewWriterLevel(cw, gzip.BestSpeed)
	if err != nil {
		return nil, err
	}
	return &sealWriter{zw: zw, cw: cw}, nil
}

func (w *sealWriter) Write(p []byte) (int, error) {
	if w.closed {
		return 0, os.ErrClosed
	}
	return w.zw.Write(p)
}

func (w *sealWriter) Close() error {
	if w.closed {
		return nil
	}
	w.closed = true
	return errors.Join(w.zw.Close(), w.cw.Close())
}

func Open(src io.Reader, key Key) (io.ReadCloser, error) {
	h := make([]byte, headerSize)
	if _, err := io.ReadFull(src, h); err != nil {
		return nil, err
	}
	size, err := parseHeader(h)
	if err != nil {
		return nil, err
	}
	return gzip.NewReader(newChunkReader(src, key.aead(), h, size))
}

func WriteSealed(path string, key Key, write func(io.Writer) error) error {
	return writeAtomic(path, func(dst io.Writer) error {
		w, err := Seal(dst, key)
		if err != nil {
			return err
		}
		return errors.Join(write(w), w.Close())
	})
}

func writeAtomic(path string, write func(io.Writer) error) error {
	f, err := os.CreateTemp(filepath.Dir(path), ".seal-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	if err := errors.Join(write(f), f.Close()); err != nil {
		return err
	}
	return os.Rename(f.Name(), path)
}

type fileReader struct {
	io.ReadCloser
	f *os.File
}

func OpenFile(path string, key Key) (io.ReadCloser, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	r, err := Open(f, key)
	if err != nil {
		f.Close()
		return nil, err
	}
	return &fileReader{r, f}, nil
}

func (r *fileReader) Close() error { return errors.Join(r.ReadCloser.Close(), r.f.Close()) }

func Remove(path string) error {
	if err := os.Remove(path); !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return nil
}
