package dirlist

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func TestEncodedBudgetAndResolve(t *testing.T) {
	dir := t.TempDir()
	name := "&<file>"
	if runtime.GOOS == "windows" {
		name = "&file"
	}
	if err := os.WriteFile(filepath.Join(dir, name), nil, 0600); err != nil {
		t.Fatal(err)
	}
	if got := Resolve("~/"+name, "/elsewhere", dir); got != filepath.Join(dir, name) {
		t.Fatalf("resolved %q", got)
	}
	req := Request{Files: true}
	full, err := List(context.Background(), dir, dir, req, 1<<20)
	if err != nil || full.Truncated || len(full.Entries) != 1 {
		t.Fatal(full, err)
	}
	b, err := json.Marshal(full)
	if err != nil {
		t.Fatal(err)
	}
	exact, err := List(context.Background(), dir, dir, req, len(b))
	if err != nil || exact.Truncated || len(exact.Entries) != 1 {
		t.Fatal(exact, err)
	}
	truncated, err := List(context.Background(), dir, dir, req, len(b)-1)
	if err != nil || !truncated.Truncated || len(truncated.Entries) != 0 {
		t.Fatal(truncated, err)
	}
}
