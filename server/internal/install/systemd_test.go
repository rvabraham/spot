package install

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestSystemdUserLifecycle(t *testing.T) {
	ctx := context.Background()
	var calls []string
	lingering := false
	m := userUnitsManager{
		dir: filepath.Join(t.TempDir(), "systemd", "user"),
		log: io.Discard,
		run: func(_ context.Context, name string, args ...string) ([]byte, error) {
			calls = append(calls, name+" "+strings.Join(args, " "))
			switch {
			case name == "loginctl" && args[0] == "show-user" && lingering:
				return []byte("yes\n"), nil
			case name == "loginctl" && args[0] == "enable-linger":
				lingering = true
			}
			return nil, nil
		},
	}
	executable := "/path with spaces/%test$/spot"
	first, err := m.install(ctx, executable, false)
	if err != nil || first.Socket != "started" || first.Linger != "enabled" || len(first.Written) != 2 {
		t.Fatalf("install = %+v, %v", first, err)
	}
	service, err := os.ReadFile(first.Written[0])
	if err != nil || !strings.Contains(string(service), `ExecStart=:"/path with spaces/%%test$/spot" server run`) {
		t.Fatalf("service = %s, %v", service, err)
	}
	calls = nil
	second, err := m.install(ctx, executable, false)
	if err != nil || second.Linger != "already_on" || len(second.Written) != 0 || strings.Contains(strings.Join(calls, "\n"), "daemon-reload") {
		t.Fatalf("reinstall = %+v, %v; calls = %q", second, err, calls)
	}
	removed, err := m.uninstall(ctx)
	if err != nil || !removed.Disabled || !removed.LingerOn || !reflect.DeepEqual(removed.Removed, first.Written) {
		t.Fatalf("uninstall = %+v, %v", removed, err)
	}
	for _, path := range removed.Removed {
		if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("unit %s still exists: %v", path, err)
		}
	}
	repeat, err := m.uninstall(ctx)
	if err != nil || repeat.Disabled || !repeat.LingerOn || len(repeat.Removed) != 0 {
		t.Fatalf("repeat uninstall = %+v, %v", repeat, err)
	}
}

func TestSystemdUserProtectsForeignUnits(t *testing.T) {
	ctx := context.Background()
	m := userUnitsManager{
		dir: t.TempDir(),
		log: io.Discard,
		run: func(_ context.Context, name string, args ...string) ([]byte, error) {
			if name != "systemctl" || !reflect.DeepEqual(args, []string{"--user", "show-environment"}) {
				t.Fatalf("unexpected manager call: %s %q", name, args)
			}
			return nil, nil
		},
	}
	path := filepath.Join(m.dir, "spot.socket")
	if err := os.WriteFile(path, []byte("[Socket]\n"), 0644); err != nil {
		t.Fatal(err)
	}
	if _, err := m.install(ctx, "/tmp/spot", true); err == nil || !strings.Contains(err.Error(), "nothing was changed") {
		t.Fatalf("install = %v", err)
	}
	if _, err := m.uninstall(ctx); err == nil || !strings.Contains(err.Error(), "nothing was changed") {
		t.Fatalf("uninstall = %v", err)
	}
	if data, err := os.ReadFile(path); err != nil || string(data) != "[Socket]\n" {
		t.Fatalf("foreign unit = %q, %v", data, err)
	}
}
