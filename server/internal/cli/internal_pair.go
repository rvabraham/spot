package cli

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httputil"
	"os"
	"strings"
	"time"

	"github.com/rvabraham/spot/server/internal/devicepair"
	"github.com/rvabraham/spot/server/internal/devicepolicy"
	"github.com/spf13/cobra"
)

func newInternalPairJoinCommand() *cobra.Command {
	return &cobra.Command{Use: "pair-join STATE-DIR", Args: cobra.ExactArgs(1), RunE: func(cmd *cobra.Command, args []string) error {
		if err := devicepolicy.Current().AllowPairing(); err != nil {
			return err
		}
		root, err := serverStateRoot(args[0])
		if err != nil {
			return err
		}
		link, err := io.ReadAll(io.LimitReader(cmd.InOrStdin(), 32<<10))
		if err != nil {
			return err
		}
		out := json.NewEncoder(cmd.OutOrStdout())
		peer, err := devicepair.Join(cmd.Context(), root, strings.TrimSpace(string(link)), "", func(label, code string) error {
			return out.Encode(map[string]string{"label": label, "code": code})
		})
		if err != nil {
			return err
		}
		hosts, err := devicepair.ListHosts(root)
		if err != nil {
			return err
		}
		for _, host := range hosts {
			if host.Label == peer.Label {
				return out.Encode(map[string]string{"label": host.Label, "endpoint": host.Endpoint()})
			}
		}
		return errors.New("paired server was not saved")
	}}
}

func newInternalPairProxyCommand() *cobra.Command {
	return &cobra.Command{Use: "pair-proxy STATE-DIR ENDPOINT SOCKET", Args: cobra.ExactArgs(3), RunE: func(cmd *cobra.Command, args []string) error {
		if err := devicepolicy.Current().AllowPairing(); err != nil {
			return err
		}
		root, err := serverStateRoot(args[0])
		if err != nil {
			return err
		}
		peer, err := devicepair.LookupEndpoint(root, args[1])
		if err != nil {
			if errors.Is(err, os.ErrNotExist) {
				return errors.New("this Mac has not paired with that server")
			}
			return err
		}
		transport, closeTransport := peer.HTTPClient()
		defer closeTransport()
		ctx, cancel := context.WithCancel(cmd.Context())
		defer cancel()
		go func() {
			_, _ = io.Copy(io.Discard, cmd.InOrStdin())
			cancel()
		}()
		listener, err := net.Listen("unix", args[2])
		if err != nil {
			return err
		}
		defer listener.Close()
		if err := os.Chmod(args[2], 0600); err != nil {
			return err
		}
		server := &http.Server{Handler: pairedWebSockets(transport.Transport), ReadHeaderTimeout: 5 * time.Second}
		stop := context.AfterFunc(ctx, func() { _ = server.Close() })
		defer stop()
		err = server.Serve(listener)
		if errors.Is(err, http.ErrServerClosed) {
			return nil
		}
		return err
	}}
}

func pairedWebSockets(transport http.RoundTripper) http.Handler {
	proxy := &httputil.ReverseProxy{Transport: transport, Rewrite: func(req *httputil.ProxyRequest) {
		req.Out.URL.Scheme = "http"
		req.Out.URL.Host = "rex"
		req.Out.Host = "rex"
	}}
	mux := http.NewServeMux()
	mux.Handle("GET /api/control", proxy)
	mux.Handle("GET /api/data", proxy)
	return mux
}
