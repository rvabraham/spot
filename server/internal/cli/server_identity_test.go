package cli

import (
	"os"
	"path/filepath"
	"testing"
)

func TestPersistServerIdentity(t *testing.T) {
	root := t.TempDir()
	if err := os.Chmod(root, 0700); err != nil {
		t.Fatal(err)
	}
	host, err := persistServerIdentity(root)
	if err != nil {
		t.Fatal(err)
	}
	hostAgain, err := persistServerIdentity(root)
	if err != nil || hostAgain != host {
		t.Fatalf("host ID did not persist: %v", err)
	}
	for name, valid := range map[string]func([]byte) bool{
		"host-id": func(value []byte) bool {
			return hostIDFormat.Match(value) && string(value) == host+"\n"
		},
		"machine-owner": ownerFormat.Match,
	} {
		path := filepath.Join(root, name)
		info, err := os.Stat(path)
		if err != nil {
			t.Fatal(err)
		}
		data, err := os.ReadFile(path)
		if err != nil || info.Mode().Perm() != 0600 || !valid(data) {
			t.Errorf("invalid %s: mode %v, size %d, error %v", name, info.Mode(), len(data), err)
		}
	}
}
