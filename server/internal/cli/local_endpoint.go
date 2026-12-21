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
