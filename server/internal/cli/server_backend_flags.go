package cli

import (
	"errors"
	"fmt"
	"net/url"
	"strings"

	"github.com/spf13/cobra"
)

type serverBackendFlags struct {
	tailscale, allowMembers, allowIdentified, pluginReload bool
	hostname, controlURL, keyFile, daemonSocket            string
	tags, blockDirs                                        []string
}

func (b *serverBackendFlags) addFlags(cmd *cobra.Command) {
	f := cmd.Flags()
	f.BoolVar(&b.tailscale, "tailscale", false, "serve the API over an embedded Tailscale node")
	f.BoolVar(&b.allowMembers, "tailscale-allow-tailnet-members", false, "allow any tailnet member permitted by ACLs")
	f.BoolVar(&b.allowIdentified, "tailnet-allow-identified", false, "admit every identified caller through the host's tailscaled")
	f.BoolVar(&b.pluginReload, "block-plugin-reload", false, "reload block plugins after source changes")
	f.StringVar(&b.hostname, "tailscale-hostname", "", "set the tailnet device name")
	f.StringVar(&b.controlURL, "tailscale-control-url", "", "register the tailnet node with a custom control server")
	f.StringVar(&b.keyFile, "tailscale-auth-key-file", "", "read a Tailscale enrollment key from a file")
	f.StringVar(&b.daemonSocket, "tailscaled-socket", "", "use the tailscaled LocalAPI socket at PATH")
	f.StringArrayVar(&b.tags, "tailscale-advertise-tag", nil, "advertise an ACL tag on enrollment (repeatable)")
	f.StringArrayVar(&b.blockDirs, "block-dir", nil, "discover executable block plugins in DIR (repeatable)")
}

func (b serverBackendFlags) validate(cmd *cobra.Command, detached bool) error {
	fail := func(err error) error { return commandUsageError(cmd, err) }
	if !b.tailscale {
		if b.keyFile != "" {
			return fail(errors.New("--tailscale-auth-key-file requires --tailscale"))
		}
		if len(b.tags) > 0 {
			return fail(errors.New("--tailscale-advertise-tag requires --tailscale"))
		}
	}
	if detached && b.keyFile == "-" {
		return fail(errors.New("--tailscale-auth-key-file - (stdin) is not supported for a detached start; use a file path"))
	}
	if b.controlURL != "" {
		u, err := url.Parse(b.controlURL)
		if err != nil {
			return fail(fmt.Errorf("invalid tailscale control URL %q: %w", b.controlURL, err))
		}
		if u.Scheme != "https" && u.Scheme != "http" {
			return fail(fmt.Errorf("invalid tailscale control URL %q: scheme must be http or https", b.controlURL))
		}
		if u.Hostname() == "" {
			return fail(fmt.Errorf("invalid tailscale control URL %q: missing host", b.controlURL))
		}
	}
	for _, tag := range b.tags {
		if !strings.HasPrefix(tag, "tag:") {
			return fail(fmt.Errorf("invalid tailscale advertise tag %q: tags must start with 'tag:'", tag))
		}
	}
	return nil
}

func (b serverBackendFlags) checkAvailable(cmd *cobra.Command) error {
	if b.pluginReload || len(b.blockDirs) > 0 {
		fmt.Fprintln(cmd.ErrOrStderr(), "warning: executable block plugins are unavailable in this Spot build")
	}
	return nil
}

func (b serverBackendFlags) configureListeners(l *serverListeners) {
	l.tailscale = b.tailscale
	l.tailscaleKey = b.keyFile
	l.tailnet.Hostname = b.hostname
	l.tailnet.AllowTailnetMembers = b.allowMembers
	l.tailnet.ControlURL = b.controlURL
	l.tailnet.AdvertiseTags = b.tags
}
