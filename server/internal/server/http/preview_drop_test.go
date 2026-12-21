package http

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

func TestFilesystemLocalDrop(t *testing.T) {
	source := filepath.Join(t.TempDir(), "source.txt")
	if err := os.WriteFile(source, []byte("contents"), 0600); err != nil {
		t.Fatal(err)
	}
	b := &filesystemBlock{cwd: t.TempDir()}
	drop := func(path, name string) error {
		raw, err := json.Marshal(blockDropInput{Items: []blockDropItem{{Kind: "file", Path: path, Name: name}}})
		if err != nil {
			t.Fatal(err)
		}
		_, err = b.drop(raw)
		return err
	}
	if err := drop(source, "../outside"); err == nil {
		t.Fatal("accepted a path as the item name")
	}
	if err := drop(source, "copied.txt"); err != nil {
		t.Fatal(err)
	}
	destination := filepath.Join(b.cwd, "copied.txt")
	if value, err := os.ReadFile(destination); err != nil || string(value) != "contents" {
		t.Fatalf("copied data = %q, %v", value, err)
	}
	if err := drop(source, "copied.txt"); err == nil {
		t.Fatal("overwrote an existing file")
	}
	if err := drop(destination, "renamed.txt"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(b.cwd, "renamed.txt")); !os.IsNotExist(err) {
		t.Fatalf("same-directory drop created another file: %v", err)
	}
}
