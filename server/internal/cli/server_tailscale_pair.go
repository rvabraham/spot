package cli

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/url"
	"strings"

	"github.com/skip2/go-qrcode"
	"github.com/spf13/cobra"
)

func (t *endpoint) newServerTailscalePairCommand() *cobra.Command {
	var asJSON bool
	cmd := &cobra.Command{Use: "pair", Args: cobra.NoArgs, RunE: func(cmd *cobra.Command, _ []string) error {
		raw, err := t.readServerStatus(cmd)
		if err != nil {
			return err
		}
		var report struct {
			Tailscale tailscaleStatus `json:"tailscale"`
		}
		if err := json.Unmarshal(raw, &report); err != nil {
			return err
		}
		address, err := pairingURL(report.Tailscale, t.networkInvocation())
		if err != nil {
			return err
		}
		if asJSON {
			return writePairingJSON(cmd.OutOrStdout(), address)
		}
		return writePairing(cmd.OutOrStdout(), address)
	}}
	cmd.Flags().BoolVar(&asJSON, "json", false, "output the address as JSON")
	return cmd
}

// ? Shared-server diagnostics are not available in the fixture.
func pairingURL(status tailscaleStatus, invocation string) (string, error) {
	switch status.State {
	case "":
		return "", errors.New("this server does not support Tailscale")
	case "disabled":
		return "", fmt.Errorf("tailscale is off (turn it on with '%s server tailscale on')", invocation)
	case "needs_login":
		return "", fmt.Errorf("tailscale needs you to sign in (run '%s server tailscale login')", invocation)
	case "needs_machine_approval":
		return "", errors.New("tailscale is waiting for this device to be approved in the admin console")
	}
	if status.State != "running" || status.HTTPS.State != "available" || status.HTTPS.URL == "" {
		return "", errors.New("tailscale HTTPS is not ready yet (try again in a few seconds)")
	}
	u, err := url.Parse(status.HTTPS.URL)
	if err != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || u.ForceQuery || (u.Path != "" && u.Path != "/") {
		return "", errors.New("invalid tailscale HTTPS address")
	}
	return u.String(), nil
}

func writePairingJSON(out io.Writer, address string) error {
	encoder := json.NewEncoder(out)
	encoder.SetIndent("", "  ")
	return encoder.Encode(struct {
		URL string `json:"url"`
	}{address})
}

func (t *endpoint) networkInvocation() string {
	if t.server == "" {
		return "spot"
	}
	server := t.server
	if strings.ContainsAny(server, " \t\n'") {
		server = shellQuote(server)
	}
	return "spot -S " + server
}

func writePairing(out io.Writer, address string) error {
	qr, err := renderQRCode(address)
	if err != nil {
		return err
	}
	_, err = fmt.Fprintf(out, "Tap \"Pair via QR Code\" in Spot on your other device.\n\n%s\n%s\nYour device must be connected to the same Tailscale network.\n", qr, address)
	return err
}

// ? Plain output omits the native terminal color mode.
func renderQRCode(address string) (string, error) {
	code, err := qrcode.New(address, qrcode.Medium)
	if err != nil {
		return "", err
	}
	return code.ToSmallString(true), nil
}
