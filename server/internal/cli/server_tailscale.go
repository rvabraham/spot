package cli

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/rvabraham/spot/server/internal/tailnet"
	"github.com/spf13/cobra"
)

type tailscaleEnableOptions struct {
	Hostname            string   `json:"hostname,omitempty"`
	AllowTailnetMembers bool     `json:"allow_tailnet_members"`
	AuthKey             string   `json:"auth_key,omitempty"`
	AdvertiseTags       []string `json:"advertise_tags,omitempty"`
	ControlURL          string   `json:"control_url,omitempty"`
	Outbound            bool     `json:"outbound,omitempty"`
}

type tailscaleStatus struct {
	State      string   `json:"state"`
	DNSName    string   `json:"dns_name"`
	AuthURL    string   `json:"auth_url"`
	Error      string   `json:"error"`
	Tags       []string `json:"tags"`
	ControlURL string   `json:"control_url"`
	Outbound   bool     `json:"outbound"`
	HTTPS      struct {
		State string `json:"state"`
		URL   string `json:"url"`
	} `json:"https"`
}

func (t *endpoint) newServerTailscaleCommand() *cobra.Command {
	cmd := &cobra.Command{Use: "tailscale", Short: "Manage the server's Tailscale node", Args: cobra.NoArgs, RunE: func(cmd *cobra.Command, _ []string) error { return cmd.Help() }}
	cmd.AddCommand(t.newServerTailscaleOnCommand(), t.newServerTailscaleOffCommand(), t.newServerTailscaleLoginCommand(), t.newServerTailscaleLogoutCommand(), t.newServerTailscaleRenameCommand())
	cmd.AddCommand(t.newServerTailscalePairCommand())
	addNetworkUsageErrors(cmd)
	return cmd
}

func (t *endpoint) newServerTailscaleOnCommand() *cobra.Command {
	var options tailscaleEnableOptions
	var keyFile string
	var asJSON bool
	cmd := &cobra.Command{Use: "on", Short: "Serve the API over the tailnet", Args: cobra.NoArgs, RunE: func(cmd *cobra.Command, _ []string) error {
		return t.serverTailscaleOn(cmd, options, keyFile, asJSON)
	}}
	flags := cmd.Flags()
	flags.StringVar(&options.Hostname, "hostname", "", "tailnet device name")
	flags.BoolVar(&options.AllowTailnetMembers, "allow-tailnet-members", false, "allow any caller admitted by the tailnet")
	flags.StringVar(&keyFile, "auth-key-file", "", "read an enrollment key from FILE or '-' for stdin")
	flags.StringArrayVar(&options.AdvertiseTags, "advertise-tag", nil, "advertise an ACL tag")
	flags.StringVar(&options.ControlURL, "control-url", "", "use a custom control server")
	flags.BoolVar(&options.Outbound, "outbound", false, "also let commands and apps on this machine reach tailnet hosts through the node")
	flags.BoolVar(&asJSON, "json", false, "output the resulting state as JSON")
	return cmd
}

func (t *endpoint) newServerTailscaleOffCommand() *cobra.Command {
	return t.newTailscaleMutation("off", cobra.NoArgs, func(cmd *cobra.Command, _ []string, asJSON bool) error {
		return t.serverTailscaleOff(cmd, asJSON)
	})
}

func (t *endpoint) newServerTailscaleLogoutCommand() *cobra.Command {
	return t.newTailscaleMutation("logout", cobra.NoArgs, func(cmd *cobra.Command, _ []string, asJSON bool) error {
		return t.renderTailscaleResult(cmd, "server.tailscale.logout", nil, asJSON)
	})
}

func (t *endpoint) newServerTailscaleLoginCommand() *cobra.Command {
	return t.newTailscaleMutation("login", cobra.NoArgs, func(cmd *cobra.Command, _ []string, asJSON bool) error {
		return t.renderTailscaleResult(cmd, "server.tailscale.login", nil, asJSON)
	})
}

func (t *endpoint) newServerTailscaleRenameCommand() *cobra.Command {
	return t.newTailscaleMutation("rename NAME", cobra.ExactArgs(1), func(cmd *cobra.Command, args []string, asJSON bool) error {
		payload, _ := json.Marshal(map[string]string{"hostname": args[0]})
		return t.renderTailscaleResult(cmd, "server.tailscale.rename", payload, asJSON)
	})
}

func (t *endpoint) newTailscaleMutation(use string, args cobra.PositionalArgs, run func(*cobra.Command, []string, bool) error) *cobra.Command {
	var asJSON bool
	cmd := &cobra.Command{Use: use, Args: args, RunE: func(cmd *cobra.Command, operands []string) error {
		return run(cmd, operands, asJSON)
	}}
	cmd.Flags().BoolVar(&asJSON, "json", false, "output the resulting state as JSON")
	return cmd
}

func (t *endpoint) serverTailscaleOn(cmd *cobra.Command, options tailscaleEnableOptions, keyFile string, asJSON bool) error {
	controlURL, err := tailnet.ValidateControlURL(options.ControlURL)
	if err != nil {
		return withExitStatus(2, err)
	}
	options.ControlURL = controlURL
	if err := tailnet.ValidateTags(options.AdvertiseTags, options.AllowTailnetMembers); err != nil {
		return withExitStatus(2, err)
	}
	if keyFile != "" {
		key, err := readTailscaleAuthKey(cmd.InOrStdin(), keyFile)
		if err != nil {
			return err
		}
		options.AuthKey = key
	}
	payload, err := json.Marshal(options)
	if err != nil {
		return err
	}
	return t.renderTailscaleResult(cmd, "server.tailscale.enable", payload, asJSON)
}

func readTailscaleAuthKey(in io.Reader, path string) (string, error) {
	var data []byte
	var err error
	if path == "-" {
		data, err = io.ReadAll(in)
		if err != nil {
			return "", fmt.Errorf("reading tailscale auth key from stdin: %w", err)
		}
	} else {
		data, err = os.ReadFile(path)
		if err != nil {
			return "", fmt.Errorf("reading tailscale auth key: %w", err)
		}
	}
	key := strings.TrimSpace(string(data))
	if key == "" {
		return "", errors.New("tailscale auth key is empty")
	}
	return key, nil
}

func (t *endpoint) serverTailscaleOff(cmd *cobra.Command, asJSON bool) error {
	return t.renderTailscaleResult(cmd, "server.tailscale.disable", nil, asJSON)
}

// ? The fixture sends one request; it doesn't wait for local lifecycle transitions.
func (t *endpoint) renderTailscaleResult(cmd *cobra.Command, method string, payload json.RawMessage, asJSON bool) error {
	raw, err := t.callAPIMethod(cmd, "", method, payload)
	if err != nil {
		return err
	}
	var result struct {
		Tailscale json.RawMessage `json:"tailscale"`
	}
	if err := json.Unmarshal(raw, &result); err != nil {
		return err
	}
	if asJSON {
		return renderAPIJSON(cmd.OutOrStdout(), result.Tailscale, true)
	}
	var status tailscaleStatus
	if err := json.Unmarshal(result.Tailscale, &status); err != nil {
		return err
	}
	if err := writeTailscaleStatus(cmd.OutOrStdout(), status); err != nil {
		return err
	}
	if method == "server.tailscale.login" && status.AuthURL == "" && status.State != "running" {
		_, err := fmt.Fprintln(cmd.OutOrStdout(), "no sign-in link yet; run again")
		return err
	}
	return nil
}

// ? Only the recovered basic status fields are rendered.
func writeTailscaleStatus(out io.Writer, status tailscaleStatus) error {
	if _, err := fmt.Fprintf(out, "tailscale: %s\n", strings.ReplaceAll(status.State, "_", " ")); err != nil {
		return err
	}
	for _, field := range []struct{ label, value string }{
		{"dns name", status.DNSName},
		{"authenticate", status.AuthURL},
		{"error", status.Error},
		{"tags", strings.Join(status.Tags, ", ")},
		{"control server", status.ControlURL},
		{"outbound", outboundDescription(status.Outbound)},
		{"https", status.HTTPS.State},
	} {
		if field.value == "" {
			continue
		}
		if _, err := fmt.Fprintf(out, "  %s: %s\n", field.label, field.value); err != nil {
			return err
		}
	}
	return nil
}

func outboundDescription(enabled bool) string {
	if enabled {
		return "on, so this machine reaches tailnet hosts through it"
	}
	return ""
}
