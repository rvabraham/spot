package terminal

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/rvabraham/spot/server/internal/cgroup"
	"github.com/rvabraham/spot/server/sdk/apitypes"
)

func TestTerminalCgroupLifecycle(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "cgroup.procs"), nil, 0600); err != nil {
		t.Fatal(err)
	}
	for _, dir := range []string{"terminal-stale", "unrelated"} {
		if err := os.Mkdir(filepath.Join(root, dir), 0700); err != nil {
			t.Fatal(err)
		}
	}
	manager, err := cgroup.Open(root)
	if err != nil {
		t.Fatal(err)
	}
	c := &Creator{Cgroups: manager}
	id := apitypes.NewBlockID()
	first := c.newCgroup(id)
	if first == nil || first.Name() != "terminal-"+strings.TrimPrefix(id.String(), "block:") {
		t.Fatal("no cgroup with block id")
	}
	second := c.newCgroup(apitypes.NewBlockID())
	if second == nil {
		t.Fatal("no second cgroup")
	}
	for _, name := range []string{first.Name(), second.Name(), "unrelated"} {
		if _, err := os.Stat(filepath.Join(root, name)); err != nil {
			t.Fatal(err)
		}
	}
	for _, group := range []*terminalCgroup{first, second} {
		dir, err := group.OpenDir()
		if err != nil {
			t.Fatal(err)
		}
		dir.Close()
		if err := group.Remove(); err != nil {
			t.Fatal(err)
		}
	}
	for _, name := range []string{first.Name(), second.Name(), "terminal-stale"} {
		if _, err := os.Stat(filepath.Join(root, name)); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("%s still exists: %v", name, err)
		}
	}
}
