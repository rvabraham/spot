package tailnet

import (
	"crypto/sha256"
	"fmt"
	"net/url"
	"path/filepath"
	"strings"

	"github.com/rvabraham/spot/server/internal/server"
	"tailscale.com/util/dnsname"
)

func ValidateControlURL(raw string) (string, error) {
	if raw == "" {
		return "", nil
	}
	u, err := url.Parse(raw)
	if err != nil {
		return "", fmt.Errorf("invalid tailscale control URL %q: expected a host without credentials, query or fragment", raw)
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return "", fmt.Errorf("invalid tailscale control URL %q: scheme must be http or https", raw)
	}
	if u.User != nil || u.Hostname() == "" || u.ForceQuery || u.RawQuery != "" || u.Fragment != "" {
		return "", fmt.Errorf("invalid tailscale control URL: expected a host without credentials, query or fragment")
	}
	return strings.TrimRight(u.String(), "/"), nil
}

func ValidateTags(tags []string, allowMembers bool) error {
	if len(tags) > 0 && !allowMembers {
		return fmt.Errorf("--advertise-tag requires --allow-tailnet-members")
	}
	for _, tag := range tags {
		if name, ok := strings.CutPrefix(tag, "tag:"); !ok || dnsname.ValidLabel(name) != nil {
			return fmt.Errorf("invalid tailscale ACL tag %q (want tag:name)", tag)
		}
	}
	return nil
}

func resolveConfig(defaults, input server.ServerTailscaleEnableInput) (server.ServerTailscaleEnableInput, error) {
	if input.Hostname == "" {
		input.Hostname = defaults.Hostname
	}
	if input.Hostname == "" {
		input.Hostname = "spot"
	}
	if input.ControlURL == "" {
		input.ControlURL = defaults.ControlURL
	}
	input.AllowTailnetMembers = input.AllowTailnetMembers || defaults.AllowTailnetMembers
	if err := dnsname.ValidLabel(input.Hostname); err != nil {
		return input, fmt.Errorf("constructing tailscale node: %w", err)
	}
	var err error
	input.ControlURL, err = ValidateControlURL(input.ControlURL)
	if err == nil {
		err = ValidateTags(input.AdvertiseTags, input.AllowTailnetMembers)
	}
	return input, err
}

func stateDir(root, controlURL string) string {
	name := "node"
	if controlURL != "" {
		hash := sha256.Sum256([]byte(controlURL))
		name += fmt.Sprintf("-%x", hash[:8])
	}
	return filepath.Join(root, "tsnet", name)
}
