package localendpoint

import (
	"context"
	"errors"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strings"
)

type Endpoint struct {
	Network string
	Address string
}

func Parse(value string) (Endpoint, error) {
	if path, ok := strings.CutPrefix(value, "unix://"); ok {
		if runtime.GOOS == "darwin" {
			if decoded, err := url.PathUnescape(path); err == nil {
				path = decoded
			}
		}
		if !filepath.IsAbs(path) {
			return Endpoint{}, errors.New("an absolute Unix socket path is required")
		}
		return Endpoint{"unix", path}, nil
	}
	if path, ok := strings.CutPrefix(value, "npipe:////./pipe/"); ok && path != "" && !strings.ContainsAny(path, "/\\\x00") {
		return Endpoint{"npipe", `\\.\pipe\` + path}, nil
	}
	return Endpoint{}, errors.New("a local unix:// or npipe: endpoint is required")
}

func (e Endpoint) String() string {
	if e.Network == "npipe" {
		return "npipe:////./pipe/" + strings.TrimPrefix(e.Address, `\\.\pipe\`)
	}
	if runtime.GOOS == "darwin" {
		return (&url.URL{Scheme: "unix", Path: e.Address}).String()
	}
	return "unix://" + e.Address
}

func (e Endpoint) Dial(ctx context.Context) (net.Conn, error) {
	if e.Network == "npipe" {
		conn, err := dialPipe(ctx, e.Address)
		if err != nil {
			return nil, &net.OpError{Op: "dial", Net: "npipe", Err: err}
		}
		return conn, nil
	}
	return (&net.Dialer{}).DialContext(ctx, "unix", e.Address)
}

func (e Endpoint) Listen(mode os.FileMode) (net.Listener, error) {
	if e.Network == "npipe" {
		return listenPipe(e.Address)
	}
	ln, err := net.ListenUnix("unix", &net.UnixAddr{Name: e.Address, Net: "unix"})
	if err != nil {
		return nil, err
	}
	if err := os.Chmod(e.Address, mode); err != nil {
		_ = ln.Close()
		return nil, err
	}
	return ln, nil
}
