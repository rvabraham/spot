package sealfile

import (
	"bytes"
	"crypto/rand"
	"io"
	"testing"
)

func TestSealRoundTripAndTamper(t *testing.T) {
	key := NewKey()
	text := make([]byte, 2*chunkSize+31)
	if _, err := rand.Read(text); err != nil {
		t.Fatal(err)
	}
	var buf bytes.Buffer
	w, err := Seal(&buf, key)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := w.Write(text); err != nil {
		t.Fatal(err)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	read := func(blob []byte) ([]byte, error) {
		r, err := Open(bytes.NewReader(blob), key)
		if err != nil {
			return nil, err
		}
		defer r.Close()
		return io.ReadAll(r)
	}
	if got, err := read(buf.Bytes()); err != nil || !bytes.Equal(text, got) {
		t.Fatalf("round trip: %v (%d bytes)", err, len(got))
	}
	bad := bytes.Clone(buf.Bytes())
	bad[len(bad)-1] ^= 1
	if _, err := read(bad); err == nil {
		t.Fatal("tampered blob accepted")
	}
	if _, err := read(bad[:len(bad)-1]); err == nil {
		t.Fatal("truncated blob accepted")
	}
}
