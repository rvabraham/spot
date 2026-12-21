package cli

import (
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"os"
	"time"

	"github.com/spf13/cobra"
)

func newInternalWebSocketProxyCommand() *cobra.Command {
	return &cobra.Command{Use: "websocket-proxy ENDPOINT SOCKET", Args: cobra.ExactArgs(2), RunE: func(cmd *cobra.Command, args []string) error {
		target, err := url.Parse(args[0])
		if err != nil || !isWebSocketProxyTarget(target) {
			return errors.New("expected an HTTP or HTTPS server address without credentials, query or fragment")
		}
		transport := http.DefaultTransport.(*http.Transport).Clone()
		defer transport.CloseIdleConnections()
		transport.ResponseHeaderTimeout = 5 * time.Second
		return serveUnixWebSockets(cmd.Context(), cmd.InOrStdin(), args[1], proxiedWebSockets(target, transport))
	}}
}

func isWebSocketProxyTarget(target *url.URL) bool {
	return target != nil && (target.Scheme == "http" || target.Scheme == "https") &&
		target.Hostname() != "" && target.User == nil && target.Fragment == "" &&
		target.RawQuery == "" && !target.ForceQuery && (target.Path == "" || target.Path == "/")
}

func proxiedWebSockets(target *url.URL, transport http.RoundTripper) http.Handler {
	proxy := &httputil.ReverseProxy{Transport: transport, Rewrite: func(req *httputil.ProxyRequest) {
		req.SetURL(target)
		req.Out.Host = target.Host
	}}
	mux := http.NewServeMux()
	mux.Handle("GET /api/control", proxy)
	mux.Handle("GET /api/data", proxy)
	return mux
}

func serveUnixWebSockets(ctx context.Context, lifetime io.Reader, path string, handler http.Handler) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	go func() {
		_, _ = io.Copy(io.Discard, lifetime)
		cancel()
	}()
	listener, err := net.Listen("unix", path)
	if err != nil {
		return err
	}
	defer listener.Close()
	if err := os.Chmod(path, 0600); err != nil {
		return err
	}
	server := &http.Server{Handler: handler, ReadHeaderTimeout: 5 * time.Second}
	stop := context.AfterFunc(ctx, func() { _ = server.Close() })
	defer stop()
	err = server.Serve(listener)
	if errors.Is(err, http.ErrServerClosed) {
		return nil
	}
	return err
}
