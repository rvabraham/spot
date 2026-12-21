package loginbroker

import (
	"os"
	"path/filepath"
	"testing"
)

func TestAccountsPolicy(t *testing.T) {
	path := filepath.Join(t.TempDir(), "accounts.jsonc")
	data := []byte(`{
		// Only root callers may select cedar.
		"version": 1,
		"accounts": {
			"cedar": {"principals": ["peer:0",]},
			"*": {"principals": ["peer:123"]},
		},
		"defaults": {"peer:0": "cedar"},
	}`)
	if err := os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
	p, err := readPolicy(path)
	if err != nil {
		t.Fatal(err)
	}
	if got, err := p.selectAccount("", 0); err != nil || got != "cedar" {
		t.Fatalf("default = %q, %v", got, err)
	}
	if !p.allows("cedar", 0, 1001) || p.allows("pine", 0, 1002) {
		t.Fatal("explicit peer grant must authorize only the named account")
	}
	if !p.allows("pine", 123, 1002) || p.allows("root", 123, 0) || p.allows("daemon", 123, 1) {
		t.Fatal("wildcard grant must authorize regular accounts only")
	}
	if err := os.WriteFile(path, []byte(`{"version":1,"accounts":{}}`), 0600); err != nil {
		t.Fatal(err)
	}
	next, err := readPolicy(path)
	if err != nil || next.allows("cedar", 0, 1001) {
		t.Fatalf("reloaded policy did not revoke the grant: %v", err)
	}
}
