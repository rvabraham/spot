package script

import (
	"os"
	"path/filepath"
	"runtime"
)

func ConfigPath() (string, error) {
	if path := os.Getenv("SPOT_CONFIG"); path != "" {
		return filepath.Abs(path)
	}
	if runtime.GOOS == "windows" {
		dir, err := os.UserConfigDir()
		return filepath.Join(dir, "spot", "init.lua"), err
	}
	dir := os.Getenv("XDG_CONFIG_HOME")
	if dir == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", err
		}
		dir = filepath.Join(home, ".config")
	}
	return filepath.Abs(filepath.Join(dir, "spot", "init.lua"))
}
