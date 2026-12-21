package cli

import (
	"bytes"
	"encoding/binary"
	"io"
	"testing"
)

func TestMicrophoneWAV(t *testing.T) {
	pcm := []byte{1, 0, 254, 255, 3, 0}
	header := waveHeader(uint32(len(pcm)))
	binary.LittleEndian.PutUint16(header[22:], 1)
	binary.LittleEndian.PutUint32(header[24:], 16000)
	binary.LittleEndian.PutUint32(header[28:], 32000)
	binary.LittleEndian.PutUint16(header[32:], 2)
	wav := append(append(header, pcm...), []byte("LIST\x00\x00\x00\x00")...)
	src, err := microphoneWAV(bytes.NewReader(wav))
	if err != nil {
		t.Fatal(err)
	}
	got, err := io.ReadAll(src)
	if err != nil || !bytes.Equal(got, pcm) {
		t.Fatalf("PCM = %v, %v", got, err)
	}
	if _, err := microphoneWAV(bytes.NewReader(waveHeader(0))); err == nil {
		t.Fatal("accepted speaker PCM as microphone PCM")
	}
}
