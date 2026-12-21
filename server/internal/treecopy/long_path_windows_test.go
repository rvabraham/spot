package treecopy

import (
	"archive/tar"
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestPlanPackExtractLongPath(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	relative := filepath.Join(strings.Repeat("a", 100), strings.Repeat("b", 100), strings.Repeat("c", 100), "data")
	source := filepath.Join(root, relative)
	if err := os.MkdirAll(filepath.Dir(source), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(source, []byte("long path"), 0600); err != nil {
		t.Fatal(err)
	}
	plan, err := NewPlan(ctx, root, "tree", true)
	if err != nil {
		t.Fatal(err)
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
	totals := plan.Totals()
	if err := Extract(ctx, tr, &archive, header, dst, &totals); err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(filepath.Join(dst, "tree", relative))
	if err != nil || string(got) != "long path" {
		t.Fatalf("extracted %q: %v", got, err)
	}
}
