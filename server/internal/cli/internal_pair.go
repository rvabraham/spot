package cli

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"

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
		return serveUnixWebSockets(cmd.Context(), cmd.InOrStdin(), args[2], pairedWebSockets(transport.Transport))
	}}
}

func pairedWebSockets(transport http.RoundTripper) http.Handler {
	return proxiedWebSockets(&url.URL{Scheme: "http", Host: "rex"}, transport)
}
