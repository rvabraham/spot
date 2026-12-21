package cli

import (
	"fmt"
	"net"
	"net/url"
	"os"
	"path/filepath"

	"github.com/rvabraham/spot/server/internal/localendpoint"
	"github.com/rvabraham/spot/server/internal/server"
	"github.com/spf13/cobra"
)

type serverListeners struct {
	extra, origins []string
	anonymous      bool
	tailscale      bool
	tailnet        server.ServerTailscaleEnableInput
	tailscaleKey   string
}

func addServerListenerFlags(cmd *cobra.Command, l *serverListeners) {
	cmd.Flags().StringArrayVar(&l.extra, "extra-listen", nil, "add a Unix or loopback HTTP listener")
	cmd.Flags().StringArrayVar(&l.origins, "websocket-origin-pattern", nil, "allow this WebSocket origin pattern")
	cmd.Flags().BoolVar(&l.anonymous, "allow-anonymous", false, "allow unauthenticated clients on loopback TCP listeners")
}

func (l serverListeners) appendArgs(args []string) []string {
	for _, endpoint := range l.extra {
		args = append(args, "--extra-listen", endpoint)
	}
	for _, origin := range l.origins {
		args = append(args, "--websocket-origin-pattern", origin)
	}
	if l.anonymous {
		args = append(args, "--allow-anonymous")
	}
	if l.tailscale {
		args = append(args, "--tailscale")
	}
	if l.tailnet.Hostname != "" {
		args = append(args, "--tailscale-hostname", l.tailnet.Hostname)
	}
	if l.tailnet.AllowTailnetMembers {
		args = append(args, "--tailscale-allow-tailnet-members")
	}
	if l.tailnet.ControlURL != "" {
		args = append(args, "--tailscale-control-url", l.tailnet.ControlURL)
	}
	if l.tailscaleKey != "" {
		args = append(args, "--tailscale-auth-key-file", l.tailscaleKey)
	}
	for _, tag := range l.tailnet.AdvertiseTags {
		args = append(args, "--tailscale-advertise-tag", tag)
	}
	return args
}

func listenExtra(endpoint string, mode os.FileMode) (net.Listener, error) {
	if local, err := localendpoint.Parse(endpoint); err == nil && local.Network == "unix" {
		if err := requirePrivateDirectory(filepath.Dir(local.Address)); err != nil {
			return nil, err
		}
		return local.Listen(mode)
	}
	u, err := url.Parse(endpoint)
	if err == nil && u.Scheme == "http" && u.User == nil && u.Path == "" && u.RawQuery == "" && u.Fragment == "" {
		host, port, err := net.SplitHostPort(u.Host)
		if err == nil && net.ParseIP(host).IsLoopback() {
			return net.Listen("tcp", net.JoinHostPort(host, port))
		}
	}
	return nil, fmt.Errorf("extra listener requires an absolute Unix socket or numeric loopback HTTP address: %q", endpoint)
}
