package treecopy

import (
	"archive/tar"
	"bytes"
	"context"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"testing"
)

func TestPlanPackExtract(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "file"), []byte("hello"), 0600); err != nil {
		t.Fatal(err)
	}
	plan, err := NewPlan(ctx, root, "tree", true)
	if err != nil {
		t.Fatal(err)
	}
	totals := plan.Totals()
	if totals != (Totals{Roots: 1, Entries: 2, Size: 5}) {
		t.Fatalf("unexpected totals: %+v", totals)
	}
	var archive bytes.Buffer
	if err := Pack(ctx, plan, &archive); err != nil {
		t.Fatal(err)
	}
	tr := tar.NewReader(&archive)
	header, err := tr.Next()
	if err != nil {
		t.Fatal(err)
	}
	dst := t.TempDir()
	if err := Extract(ctx, tr, &archive, header, dst, &totals); err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(filepath.Join(dst, "tree", "file"))
	if err != nil || string(got) != "hello" {
		t.Fatalf("extracted %q: %v", got, err)
	}
	if err := Pack(ctx, plan, io.Discard); err != nil {
		t.Fatal(err)
	}
	if err := Pack(ctx, plan, &archive); err != nil {
		t.Fatal(err)
	}
	tr = tar.NewReader(&archive)
	header, err = tr.Next()
	if err != nil {
		t.Fatal(err)
	}
	if err := Extract(ctx, tr, &archive, header, dst, &totals); !errors.Is(err, fs.ErrExist) {
		t.Fatalf("second extract: %v", err)
	}
	stages, err := os.ReadDir(dst)
	if err != nil || len(stages) != 1 {
		t.Fatalf("destination after collision: %v, %v", stages, err)
	}
}

func TestStagingLifecycle(t *testing.T) {
	stage, err := NewStaging(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if !IsStaging(stage.path) || IsStaging(filepath.Base(stage.path)) {
		t.Fatalf("staging classification: %q", stage.path)
	}
	if err := stage.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(stage.path); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("staging remained after close: %v", err)
	}
}
