package cli

import (
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strings"
)

func (t *endpoint) serverEndpoint() string {
	address := t.server
	if address == "" {
		address = os.Getenv("SPOT_SERVER")
	}
	if runtime.GOOS == "darwin" {
		if address == "" {
			if root, err := serverStateRoot(""); err == nil {
				return "unix://" + filepath.Join(root, "server.sock")
			}
		}
		if socket, ok := strings.CutPrefix(address, "unix://"); ok {
			if path, err := url.PathUnescape(socket); err == nil {
				return "unix://" + path
			}
		}
	}
	return address
}
