package cli

import (
	"os"
	"path/filepath"
	"runtime"
)

func linuxPersonalSocket() (string, error) {
	root := os.Getenv("SPOT_RUNTIME_DIR")
	if filepath.IsAbs(root) {
		return filepath.Join(root, "server.sock"), nil
	}
	root = os.Getenv("XDG_RUNTIME_DIR")
	if filepath.IsAbs(root) {
		return filepath.Join(root, "spot", "server.sock"), nil
	}
	state, err := serverStateRoot("")
	if err != nil {
		return "", err
	}
	return filepath.Join(state, "run", "server.sock"), nil
}

func (t *endpoint) useDefaultServer() {
	if t.server != "" || runtime.GOOS != "linux" {
		return
	}
	if endpoint := os.Getenv("SPOT_SERVER"); endpoint != "" {
		t.server = endpoint
	} else if socket, err := linuxPersonalSocket(); err == nil {
		t.server = "unix://" + socket
	}
}

func (t *endpoint) isLinuxPersonalServer() bool {
	if runtime.GOOS != "linux" {
		return false
	}
	socket, err := linuxPersonalSocket()
	return err == nil && t.server == "unix://"+socket
}
