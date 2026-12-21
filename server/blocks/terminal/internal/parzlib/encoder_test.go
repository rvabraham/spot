package parzlib

import (
	"bytes"
	"compress/flate"
	"compress/zlib"
	"io"
	"runtime"
	"testing"
)

func TestEncoderRoundTripAndReuse(t *testing.T) {
	source := bytes.Repeat([]byte("abcdefghijklmnopqrstuvwxyz"), 20000)
	for _, level := range []int{flate.NoCompression, flate.BestSpeed, flate.DefaultCompression, flate.BestCompression} {
		e := New(level, 20000, 8)
		for _, src := range [][]byte{source, nil, source[:2000], source} {
			dst, err := e.Append([]byte("prefix"), src)
			if err != nil {
				t.Fatal(err)
			}
			r, err := zlib.NewReader(bytes.NewReader(dst[len("prefix"):]))
			if err != nil {
				t.Fatal(err)
			}
			got, err := io.ReadAll(r)
			_ = r.Close()
			if err != nil || !bytes.Equal(got, src) {
				t.Fatalf("level %d, source length %d, got %d bytes: %v", level, len(src), len(got), err)
			}
		}
	}
}

func TestSegmentedAdlerWithZeroLowWord(t *testing.T) {
	defer runtime.GOMAXPROCS(runtime.GOMAXPROCS(2))
	src := make([]byte, 514)
	copy(src, bytes.Repeat([]byte{255}, 256))
	src[256] = 240
	encoded, err := New(flate.DefaultCompression, 257, 2).Append(nil, src)
	if err != nil {
		t.Fatal(err)
	}
	r, err := zlib.NewReader(bytes.NewReader(encoded))
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	got, err := io.ReadAll(r)
	if err != nil || !bytes.Equal(got, src) {
		t.Fatalf("segmented round trip: got %d bytes, err %v", len(got), err)
	}
}
