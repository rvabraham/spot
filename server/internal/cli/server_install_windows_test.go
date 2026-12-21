package cli

import (
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

func TestWindowsServerRunKey(t *testing.T) {
	path := fmt.Sprintf(`Software\Spot-Test-%d-%d`, os.Getpid(), time.Now().UnixNano())
	key, _, err := registry.CreateKey(registry.CURRENT_USER, path, registry.QUERY_VALUE|registry.SET_VALUE)
	if err != nil {
		t.Fatal(err)
	}
	defer registry.DeleteKey(registry.CURRENT_USER, path)
	defer key.Close()

	exe := `C:\Program Files\Spot\spot.exe`
	config := `C:\Config Files\init.lua`
	line, err := serverRunKeyCommand(exe, []string{"--config", config})
	if err != nil {
		t.Fatal(err)
	}
	args, err := windows.DecomposeCommandLine(line)
	if err != nil || len(args) != 5 || args[0] != exe || args[4] != config {
		t.Fatalf("startup arguments: %v (%v)", args, err)
	}
	if _, err := serverRunKeyCommand(exe, []string{"--listen", "nonlocal"}); err == nil || !strings.Contains(err.Error(), "unknown flag") {
		t.Fatalf("expected invalid flags to be rejected, got %v", err)
	}
	for _, changed := range []bool{true, false} {
		value, err := writeServerRunKey(key, line)
		if err != nil || value.Changed != changed || value.Command != line {
			t.Fatalf("install: %+v (%v)", value, err)
		}
	}
	value, err := deleteServerRunKey(key)
	if err != nil || value == nil || value.Command != line {
		t.Fatalf("uninstall: %+v (%v)", value, err)
	}
	if value, err = deleteServerRunKey(key); err != nil || value != nil {
		t.Fatalf("second uninstall: %+v (%v)", value, err)
	}
}
