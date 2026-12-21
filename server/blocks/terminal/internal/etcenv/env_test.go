package etcenv

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestFillPreservesExistingAndSkipsReserved(t *testing.T) {
	path := filepath.Join(t.TempDir(), "environment")
	data := "KEEP=default\nGODEBUG=unsafe\nOSC7577_TOKEN=unsafe\nexport QUOTED='literal $VALUE'\nREMOVE=old\nREMOVE\nMULTI=left\\\nright\n"
	if err := os.WriteFile(path, []byte(data), 0600); err != nil {
		t.Fatal(err)
	}
	got, err := Fill([]string{"KEEP=explicit"}, path)
	want := []string{"KEEP=explicit", "QUOTED=literal $VALUE", "MULTI=leftright"}
	if err != nil || !slices.Equal(got, want) {
		t.Fatalf("Fill: %q %v", got, err)
	}
}

func TestReadOmitsIncompleteLinePastLimit(t *testing.T) {
	path := filepath.Join(t.TempDir(), "environment")
	if err := os.WriteFile(path, []byte("A=ok\nB="+strings.Repeat("x", maxSize)), 0600); err != nil {
		t.Fatal(err)
	}
	got, err := Read(path)
	if err != nil || !slices.Equal(got, []string{"A=ok"}) {
		t.Fatalf("Read: %q %v", got, err)
	}
}
