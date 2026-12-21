//go:build unix

package kittymedium

import (
	"os"
	"path/filepath"
	"testing"
)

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
