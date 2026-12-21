package install

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func TestInstallSystemdUserRequestsLinger(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("systemd user install requires Linux")
	}
	dir := t.TempDir()
	t.Setenv("PATH", dir)
	t.Setenv("XDG_CONFIG_HOME", dir)
	t.Setenv("LINGER_REQUEST", filepath.Join(dir, "linger"))
	for name, script := range map[string]string{
		"systemctl": "#!/bin/sh\nexit 0\n",
		"loginctl":  "#!/bin/sh\ncase \"$1\" in\nshow-user) echo no;;\nenable-linger) printf '%s' \"$2\" > \"$LINGER_REQUEST\";;\n*) exit 1;;\nesac\n",
	} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(script), 0700); err != nil {
			t.Fatal(err)
		}
	}
	result, err := InstallSystemdUser(context.Background())
	if err != nil || result.Linger != "on" {
		t.Fatalf("InstallSystemdUser: linger=%q, err=%v", result.Linger, err)
	}
	if uid, err := os.ReadFile(filepath.Join(dir, "linger")); err != nil || len(uid) == 0 {
		t.Fatalf("missing enable-linger request: uid=%q err=%v", uid, err)
	}
}
