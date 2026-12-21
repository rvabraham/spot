package cli

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/rvabraham/spot/server/internal/localendpoint"
)

func resolveLocalEndpoint(value string) (localendpoint.Endpoint, error) {
	if value == "" && runtime.GOOS == "windows" {
		return localendpoint.Default(os.Getenv("SPOT_RUNTIME_DIR"))
	}
	return localendpoint.Parse(value)
}

func isLocalEndpoint(value string) bool {
	return strings.HasPrefix(value, "unix://") || strings.HasPrefix(value, "npipe:") || value == "" && runtime.GOOS == "windows"
}

func macOSServerPaths(endpoint localendpoint.Endpoint, stateDir string) (state, log string, err error) {
	if stateDir != "" {
		return stateDir, endpointLogPath(stateDir, endpoint), nil
	}
	root, err := serverStateRoot("")
	if err != nil {
		return "", "", err
	}
	hash := sha256.Sum256([]byte(endpoint.String()))
	base := filepath.Join(root, "servers", fmt.Sprintf("%x", hash))
	return base, base + ".log", nil
}

func windowsServerState(endpoint localendpoint.Endpoint, dir string) (string, error) {
	if dir != "" {
		if !filepath.IsAbs(dir) {
			return "", errors.New("state root must be absolute")
		}
		return dir, nil
	}
	base := os.Getenv("LocalAppData")
	if !filepath.IsAbs(base) {
		return "", errors.New("LocalAppData must be absolute")
	}
	key := sha256.Sum256([]byte(endpoint.Address))
	dir = filepath.Join(base, "spot", "servers", fmt.Sprintf("%x", key))
	return dir, os.MkdirAll(dir, 0700)
}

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
