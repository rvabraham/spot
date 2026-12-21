package cli

import (
	"fmt"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"strings"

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
	cmd.Flags().BoolVar(&l.tailscale, "tailscale", false, "also serve the API over the tailnet as an embedded tsnet node")
	cmd.Flags().StringVar(&l.tailnet.Hostname, "tailscale-hostname", "spot", "tailnet device name for --tailscale")
	cmd.Flags().BoolVar(&l.tailnet.AllowTailnetMembers, "tailscale-allow-tailnet-members", false, "allow any tailnet member permitted by ACLs to reach Spot")
	cmd.Flags().StringVar(&l.tailnet.ControlURL, "tailscale-control-url", "", "register with the control server at URL, such as Headscale")
	cmd.Flags().StringVar(&l.tailscaleKey, "tailscale-auth-key-file", "", "read a one-time auth key from FILE ('-' for stdin)")
	cmd.Flags().StringArrayVar(&l.tailnet.AdvertiseTags, "tailscale-advertise-tag", nil, "advertise ACL TAG when --tailscale enrolls the node (repeatable)")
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
	if socket, ok := strings.CutPrefix(endpoint, "unix://"); ok && filepath.IsAbs(socket) {
		if err := requirePrivateDirectory(filepath.Dir(socket)); err != nil {
			return nil, err
		}
		ln, err := net.Listen("unix", socket)
		if err != nil {
			return nil, err
		}
		if err := os.Chmod(socket, mode); err != nil {
			_ = ln.Close()
			return nil, err
		}
		return ln, nil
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
