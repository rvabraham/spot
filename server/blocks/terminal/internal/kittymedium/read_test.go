package kittymedium

import (
	"bytes"
	"encoding/base64"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/rvabraham/spot/server/blocks/terminal/internal/kittyapc"
)

func transfer(t *testing.T, control, path string) kittyapc.Transmission {
	t.Helper()
	wire := fmt.Sprintf("\x1b_G%s;%s\x1b\\", control, base64.StdEncoding.EncodeToString([]byte(path)))
	tx, ok := kittyapc.Inspect([]byte(wire))
	if !ok {
		t.Fatalf("invalid fixture %q", wire)
	}
	return tx
}

func TestReadFileRange(t *testing.T) {
	dir := t.TempDir()
	name := filepath.Join(dir, "tty-graphics-protocol-data")
	if err := os.WriteFile(name, []byte("skipRGBtrailing"), 0600); err != nil {
		t.Fatal(err)
	}
	tx := transfer(t, "t=t,f=24,s=1,v=1,O=4,S=3", name)
	got, err := AppendImage([]byte("start"), tx, Options{TempDir: dir, MaxBytes: 8})
	if err != nil || string(got) != "startRGB" {
		t.Fatalf("read: %q %v", got, err)
	}
	if _, err := os.Stat(name); !os.IsNotExist(err) {
		t.Fatalf("temporary file still present: %v", err)
	}
}

func TestReadFileRejectsLinksAndBounds(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "image")
	link := filepath.Join(dir, "link")
	if err := os.WriteFile(path, []byte("RGBA"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(path, link); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		path  string
		limit int64
	}{
		{link, 16},
		{path, 3},
	} {
		got, err := AppendImage([]byte("unchanged"), transfer(t, "t=f,f=32,s=1,v=1", tc.path), Options{MaxBytes: tc.limit})
		if err == nil || !bytes.Equal(got, []byte("unchanged")) {
			t.Fatalf("read should have failed: %q %v", got, err)
		}
	}
}

func TestCopyUnalignedSharedRange(t *testing.T) {
	path := filepath.Join(t.TempDir(), "image")
	if err := os.WriteFile(path, []byte("skipRGBA"), 0600); err != nil {
		t.Fatal(err)
	}
	f, err := openFile(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.close()
	tx := transfer(t, "t=s,f=32,s=1,v=1,O=4,S=4", "/sample")
	got, err := readSharedMemoryRange(f, tx, Options{MaxBytes: 4})
	if err != nil || string(got) != "RGBA" {
		t.Fatalf("shared read: %q %v", got, err)
	}
}
