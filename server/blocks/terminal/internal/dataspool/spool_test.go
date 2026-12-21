package dataspool

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/rvabraham/spot/server/blocks/terminal/internal/sealfile"
)

func TestSealedSpoolReadEvictAndClose(t *testing.T) {
	dir := t.TempDir()
	s := New(Config{Dir: dir, Key: sealfile.NewKey(), MaxBlobs: 2})
	defer s.Close()
	data := bytes.Repeat([]byte("one-two-three"), 10000)
	first, err := s.PutBytes("capture", data)
	if err != nil {
		t.Fatal(err)
	}
	for _, off := range []int64{20000, 20100, 5, 405} {
		chunk, err := s.ReadChunk(first.ID, off, 400)
		if err != nil || !bytes.Equal(chunk.Data, data[off:off+400]) || chunk.EOF {
			t.Fatalf("read at %d: %v", off, err)
		}
	}
	for _, kind := range []string{"ports", "clipboard"} {
		if _, err := s.PutBytes(kind, []byte(kind)); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := s.ReadChunk(first.ID, 0, 10); !errors.Is(err, ErrNotFound) {
		t.Fatalf("evicted blob: %v", err)
	}
	if latest, ok := s.Newest("clipboard"); !ok || latest.ID <= first.ID {
		t.Fatalf("newest clipboard: %v %v", latest, ok)
	}
	s.Close()
	if files, err := filepath.Glob(filepath.Join(dir, "*")); err != nil || len(files) != 0 {
		t.Fatalf("spool files after close: %v %v", files, err)
	}
}

func TestSpoolExpiryAndRejectedWrite(t *testing.T) {
	dir := t.TempDir()
	now := time.Now()
	s := New(Config{Dir: dir, Key: sealfile.NewKey(), TTL: time.Hour, MaxBytes: 3, Now: func() time.Time { return now }})
	defer s.Close()
	if _, err := s.PutBytes("capture", []byte("four")); err == nil {
		t.Fatal("oversized blob accepted")
	}
	if files, err := os.ReadDir(dir); err != nil || len(files) != 0 {
		t.Fatalf("files after rejected write: %v %v", files, err)
	}
	b, err := s.PutBytes("capture", []byte("abc"))
	if err != nil {
		t.Fatal(err)
	}
	now = now.Add(time.Hour)
	if _, err := s.ReadChunk(b.ID, 0, 3); !errors.Is(err, ErrNotFound) {
		t.Fatalf("expired blob: %v", err)
	}
}
