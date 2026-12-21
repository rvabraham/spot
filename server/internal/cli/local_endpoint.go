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
