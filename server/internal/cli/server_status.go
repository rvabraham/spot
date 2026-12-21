package cli

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/spf13/cobra"
)

type serverListener struct {
	Endpoint  string   `json:"endpoint"`
	Addresses []string `json:"addresses"`
	Transport string   `json:"transport"`
	Admission string   `json:"admission"`
	Primary   bool     `json:"primary"`
}

type statusReport struct {
	PID          int              `json:"pid"`
	Instance     string           `json:"instance_id"`
	Host         string           `json:"host_id"`
	Started      string           `json:"started_at"`
	Version      string           `json:"rex_version"`
	Revision     int              `json:"api_revision"`
	MinRevision  int              `json:"api_min_revision"`
	ExitEmpty    bool             `json:"exit_empty"`
	SessionCount int              `json:"session_count"`
	Listeners    []serverListener `json:"listeners"`
}

func (t *endpoint) newServerStatusCommand() *cobra.Command {
	var asJSON bool
	cmd := &cobra.Command{Use: "status", Args: cobra.NoArgs, RunE: func(cmd *cobra.Command, _ []string) error {
		return t.serverStatus(cmd, asJSON)
	}}
	cmd.Flags().BoolVar(&asJSON, "json", false, "output server information as JSON")
	return cmd
}

func (t *endpoint) serverStatus(cmd *cobra.Command, asJSON bool) error {
	resolved := *t
	var state string
	if runtime.GOOS == "darwin" && resolved.server == "" {
		resolved.server = os.Getenv("SPOT_SERVER")
		if resolved.server == "" {
			var err error
			state, err = serverStateRoot("")
			if err != nil {
				return err
			}
			resolved.server = "unix://" + filepath.Join(state, "server.sock")
		}
	}
	raw, err := resolved.readServerStatus(cmd)
	if missingServerSocket(err) && state != "" && resolved.autostart() {
		if err := os.MkdirAll(state, 0700); err != nil {
			return err
		}
		if err := requirePrivateDirectory(state); err != nil {
			return err
		}
		opts := defaultServerStartOptions()
		opts.stateDir = state
		ctx, cancel := context.WithTimeout(cmd.Context(), resolved.timeout)
		defer cancel()
		raw, err = startServerAndReadStatus(ctx, strings.TrimPrefix(resolved.server, "unix://"), opts)
	}
	if err != nil {
		return err
	}
	if asJSON {
		return renderServerStatusJSON(cmd.OutOrStdout(), raw)
	}
	var report statusReport
	if err := json.Unmarshal(raw, &report); err != nil {
		return err
	}
	return renderServerStatus(cmd.OutOrStdout(), resolved.server, report)
}

func (t *endpoint) readServerStatus(cmd *cobra.Command) (json.RawMessage, error) {
	raw, err := t.callAPIMethod(cmd, "", "server.status", nil)
	if err != nil && missingServerSocket(err) {
		return nil, t.statusUserUnitError(err)
	}
	return relayedJSON(raw, err)
}

func relayedJSON(raw json.RawMessage, err error) (json.RawMessage, error) {
	if err != nil {
		return nil, err
	}
	return raw, nil
}

func (t *endpoint) statusUserUnitError(err error) error {
	if unit := systemdUnitFor(t.server, runtime.GOOS); unit != "" {
		return t.withUserUnitHint(unit, err)
	}
	if !t.autostart() {
		return t.autostartError(err)
	}
	return err
}

// ? The fixture passes through the status body without native principal and log annotations.
func renderServerStatusJSON(out io.Writer, raw json.RawMessage) error {
	return renderAPIJSON(out, raw, false)
}

func renderServerStatus(out io.Writer, endpoint string, status statusReport) error {
	if _, err := fmt.Fprintf(out, "endpoint: %s\n", endpoint); err != nil {
		return err
	}
	for _, listener := range status.Listeners {
		if _, err := fmt.Fprintf(out, "listener: %s\n", formatServerListener(listener)); err != nil {
			return err
		}
	}
	if _, err := fmt.Fprintf(out, "pid: %d\ninstance: %s\n", status.PID, status.Instance); err != nil {
		return err
	}
	if status.Host != "" {
		if _, err := fmt.Fprintf(out, "host: %s\n", status.Host); err != nil {
			return err
		}
	}
	_, err := fmt.Fprintf(out, "started: %s\nversion: %s\napi: revision %d (supports %d to %d)\nexit-empty: %t\nsessions: %d\n", status.Started, status.Version, status.Revision, status.MinRevision, status.Revision, status.ExitEmpty, status.SessionCount)
	return err
}

func formatServerListener(listener serverListener) string {
	name := listener.Endpoint
	if len(listener.Addresses) > 0 && !(len(listener.Addresses) == 1 && socketURLNamesPath(name, listener.Addresses[0])) {
		name += " -> " + strings.Join(listener.Addresses, ", ")
	}
	details := make([]string, 0, 3)
	for _, value := range []string{listener.Transport, listener.Admission} {
		if value != "" {
			details = append(details, value)
		}
	}
	if listener.Primary {
		details = append(details, "primary")
	}
	if len(details) == 0 {
		return name
	}
	return name + " (" + strings.Join(details, ", ") + ")"
}

func socketURLNamesPath(endpoint, path string) bool {
	address, err := url.Parse(endpoint)
	if err != nil || address.Host != "" || address.Path == "" {
		return false
	}
	switch strings.ToLower(address.Scheme) {
	case "unix", "login-server", "tailnet-serve":
		return address.Path == path
	}
	return false
}
