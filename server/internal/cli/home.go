package cli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"strings"

	"github.com/spf13/cobra"
)

type homeJSONRecord struct {
	ThisMachine bool   `json:"this_machine"`
	Label       string `json:"label,omitempty"`
	Endpoint    string `json:"endpoint,omitempty"`
	HostID      string `json:"host_id,omitempty"`
	Source      string `json:"source,omitempty"`
}

type homeJSONOutput struct {
	Home         homeJSONRecord  `json:"home"`
	Principal    json.RawMessage `json:"principal,omitempty"`
	Account      json.RawMessage `json:"account,omitempty"`
	Config       json.RawMessage `json:"config,omitempty"`
	legacyHostID string
}

var errHomeUnreachable = errors.New("home is not reachable")

func (t *endpoint) newHomeCommand() *cobra.Command {
	var asJSON bool
	cmd := &cobra.Command{Use: "home", Args: cobra.NoArgs, RunE: func(cmd *cobra.Command, _ []string) error {
		return t.homeShow(cmd, asJSON)
	}}
	cmd.Flags().BoolVar(&asJSON, "json", false, "output home information as JSON")
	cmd.AddCommand(t.newHomeSetCommand(), t.newHomeUnsetCommand())
	return cmd
}

func (t *endpoint) newHomeUnsetCommand() *cobra.Command {
	return &cobra.Command{Use: "unset", Args: cobra.NoArgs, RunE: func(cmd *cobra.Command, _ []string) error {
		return t.homeUnset(cmd)
	}}
}

func (t *endpoint) newHomeSetCommand() *cobra.Command {
	var label string
	cmd := &cobra.Command{Use: "set ENDPOINT", Args: cobra.ExactArgs(1), RunE: func(cmd *cobra.Command, args []string) error {
		return t.homeSet(cmd, args[0], label)
	}}
	cmd.Flags().StringVar(&label, "label", "", "call the home NAME in output")
	return cmd
}

func homeRecordPath() (string, error) {
	root, err := serverStateRoot("")
	if err != nil {
		return "", err
	}
	return filepath.Join(root, "home.json"), nil
}

func (t *endpoint) hostsTarget() (endpoint, homeJSONRecord, error) {
	if t.server != "" && !t.inferredServer {
		return *t, homeJSONRecord{}, nil
	}
	home, err := t.homeConnectConfig()
	if err != nil {
		return endpoint{}, homeJSONRecord{}, t.homeError(err)
	}
	if home.Endpoint == "" {
		return t.pairEndpoint(), home, nil
	}
	target := *t
	target.server = home.Endpoint
	return target, home, nil
}

func (t *endpoint) callHostsStore(cmd *cobra.Command, home homeJSONRecord, method string, payload json.RawMessage) (json.RawMessage, error) {
	if home.Endpoint == "" {
		return t.callAPIMethod(cmd, "", method, payload)
	}
	return requestWithTimeout(cmd.Context(), t.timeout, method, func(ctx context.Context) (json.RawMessage, error) {
		client, err := t.openControl(ctx)
		if err != nil {
			return nil, fmt.Errorf("%w: %w", errHomeUnreachable, err)
		}
		defer client.Close()
		if home.HostID != "" {
			raw, err := client.Call(ctx, "server.status", nil)
			if err != nil {
				return nil, err
			}
			var status statusReport
			if err := json.Unmarshal(raw, &status); err != nil {
				return nil, err
			}
			if !status.matchesHost(home.HostID) {
				return nil, errors.New("home host ID changed; run spot home set to confirm the new home")
			}
		}
		return client.Call(ctx, method, payload)
	})
}

func (t *endpoint) homeShow(cmd *cobra.Command, asJSON bool) error {
	record, err := t.homeConnectConfig()
	if err != nil {
		return t.homeError(err)
	}
	out := homeJSONOutput{Home: record}
	if record.Endpoint != "" {
		status, err := t.connectHome(cmd, record)
		if err != nil {
			return err
		}
		if record.HostID != status.legacyHostID {
			if err = warnHostChanged(cmd.ErrOrStderr(), record.HostID, status.Home.HostID); err != nil {
				return err
			}
		}
		out.Principal, out.Account, out.Config = status.Principal, status.Account, status.Config
	}
	if asJSON {
		return renderHomeJSON(cmd.OutOrStdout(), out)
	}
	return renderHome(cmd.OutOrStdout(), out)
}

// ? In the fixture the home is an explicit stored endpoint, not a relay.
func (t *endpoint) connectHome(cmd *cobra.Command, record homeJSONRecord) (homeJSONOutput, error) {
	return t.inspectHome(cmd, record.Endpoint)
}

func (t *endpoint) homeConnectConfig() (homeJSONRecord, error) {
	var record homeJSONRecord
	path, err := homeRecordPath()
	if err != nil {
		return record, err
	}
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return homeJSONRecord{ThisMachine: true}, nil
	}
	if err != nil {
		return record, err
	}
	err = json.Unmarshal(data, &record)
	return record, err
}

func (t *endpoint) homeError(err error) error {
	return fmt.Errorf("reading the home: %w", err)
}

func warnHostChanged(out io.Writer, saved, current string) error {
	if saved == "" || current == "" || saved == current {
		return nil
	}
	// ? The native warning includes more endpoint context.
	_, err := fmt.Fprintf(out, "warning: home host ID changed from %s to %s\n", saved, current)
	return err
}

func (t *endpoint) inspectHome(cmd *cobra.Command, address string) (homeJSONOutput, error) {
	target := *t
	target.server = address
	raw, err := target.callAPIMethod(cmd, "", "server.whoami", nil)
	if err != nil {
		return homeJSONOutput{}, err
	}
	var result homeJSONOutput
	if err = json.Unmarshal(raw, &result); err != nil {
		return result, fmt.Errorf("reading the server.whoami reply: %w", err)
	}
	raw, err = target.readServerStatus(cmd)
	if err != nil {
		return result, err
	}
	var status struct {
		HostID       string          `json:"host_id"`
		LegacyHostID string          `json:"legacy_host_id"`
		Config       json.RawMessage `json:"config"`
	}
	if err = json.Unmarshal(raw, &status); err != nil {
		return result, fmt.Errorf("reading the server.status reply: %w", err)
	}
	result.Home = homeJSONRecord{Endpoint: address, HostID: status.HostID}
	result.legacyHostID = status.LegacyHostID
	result.Config = status.Config
	return result, nil
}

func renderHomeJSON(out io.Writer, result homeJSONOutput) error {
	return json.NewEncoder(out).Encode(result)
}

func renderHome(out io.Writer, result homeJSONOutput) error {
	if result.Home.ThisMachine {
		return renderHomeLine(out, "home", "this machine", "")
	}
	label := result.Home.Label
	if label == "" {
		return renderHomeLine(out, "home", result.Home.Endpoint, "")
	}
	return renderHomeLine(out, "home", label, result.Home.Endpoint)
}

func renderHomeLine(out io.Writer, label, value, note string) error {
	_, err := fmt.Fprintf(out, "%-10s %-34s %s\n", label, value, note)
	return err
}

func (t *endpoint) homeSet(cmd *cobra.Command, address, label string) error {
	u, err := url.Parse(address)
	if err != nil || u.User != nil || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" ||
		(u.Scheme == "unix" && (u.Host != "" || !filepath.IsAbs(u.Path))) {
		return errors.New("invalid home endpoint")
	}
	status, err := t.inspectHome(cmd, address)
	if err != nil {
		return fmt.Errorf("setting the home: %w", err)
	}
	path, err := homeRecordPath()
	if err != nil {
		return err
	}
	status.Home.Label, status.Home.Source = label, "file"
	dir := filepath.Dir(path)
	if err = os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	file, err := os.CreateTemp(dir, ".home-*")
	if err != nil {
		return err
	}
	defer os.Remove(file.Name())
	err = json.NewEncoder(file).Encode(status.Home)
	if err = errors.Join(err, file.Close()); err != nil {
		return err
	}
	if err = os.Rename(file.Name(), path); err != nil {
		return err
	}
	if label == "" {
		label = address
	}
	var host string
	if status.Home.HostID != "" {
		host = "(host " + status.Home.HostID + ")"
	}
	_, err = fmt.Fprintf(cmd.OutOrStdout(), "Home is now %s, reached at %s.\n", strings.TrimSpace(label+" "+host), address)
	return err
}

func (t *endpoint) homeUnset(cmd *cobra.Command) error {
	path, err := homeRecordPath()
	if err != nil {
		return err
	}
	if err = os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	_, err = fmt.Fprintln(cmd.OutOrStdout(), "Home is now this machine.")
	return err
}
