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
	"runtime"
	"strings"
	"time"

	wire "github.com/rvabraham/spot/server/internal/netapi/control"
	control "github.com/rvabraham/spot/server/internal/server/http"
	"github.com/spf13/cobra"
)

var macOSStatusDetails = json.RawMessage(`{"local_details":true}`)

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
	LogPath      string           `json:"log_path"`
	You          principalReport  `json:"you"`
	Tailscale    struct {
		State string `json:"state"`
	} `json:"tailscale"`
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
		local, err := resolveLocalEndpoint(resolved.server)
		if err != nil {
			return err
		}
		opts.logPath = endpointLogPath(state, local)
		ctx, cancel := context.WithTimeout(cmd.Context(), resolved.timeout)
		defer cancel()
		if _, err = startServerAndReadStatus(ctx, local, opts); err == nil {
			raw, err = resolved.readMacOSServerStatus(ctx)
		}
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
	var raw json.RawMessage
	var err error
	if runtime.GOOS == "darwin" && strings.HasPrefix(t.server, "unix://") {
		ctx, cancel := context.WithTimeout(cmd.Context(), t.timeout)
		defer cancel()
		raw, err = t.readMacOSServerStatus(ctx)
	} else {
		raw, err = t.callAPIMethod(cmd, "", "server.status", nil)
	}
	if runtime.GOOS == "darwin" && macOSServerNotRunning(err) {
		if !t.autostart() {
			return nil, t.autostartError(err)
		}
		return nil, fmt.Errorf("Error: spot server is not running\nconnecting to Spot server %s: %w", t.server, err)
	}
	if missingServerSocket(err) {
		return nil, t.statusUserUnitError(err)
	}
	return relayedJSON(raw, err)
}

func (t *endpoint) readMacOSServerStatus(ctx context.Context) (json.RawMessage, error) {
	client, err := t.openControl(ctx)
	if err != nil {
		return nil, err
	}
	defer client.Close()
	raw, err := callMacOSStatus(ctx, client)
	if err != nil {
		return nil, err
	}
	var status map[string]json.RawMessage
	if err := json.Unmarshal(raw, &status); err != nil {
		return nil, err
	}
	if status == nil {
		return nil, errors.New("missing server status")
	}
	for _, detail := range []struct{ method, from, to string }{
		{"server.version", "rex_version", "rex_version"},
		{"server.whoami", "principal", "you"},
	} {
		data, err := client.Call(ctx, detail.method, nil)
		if err != nil {
			return nil, err
		}
		var fields map[string]json.RawMessage
		if err := json.Unmarshal(data, &fields); err != nil {
			return nil, err
		}
		if value, ok := fields[detail.from]; ok {
			status[detail.to] = value
		}
	}
	local, err := resolveLocalEndpoint(t.server)
	if err != nil {
		return nil, err
	}
	status["endpoint"], _ = json.Marshal(local.String())
	if _, ok := status["log_path"]; !ok {
		if _, log, err := macOSServerPaths(local, ""); err == nil {
			status["log_path"], _ = json.Marshal(log)
		}
	}
	if _, ok := status["device_policy"]; !ok && client.HasFeature("device_policy") {
		status["device_policy"], err = json.Marshal(currentDevicePolicy().serverReport())
		if err != nil {
			return nil, err
		}
	}
	return json.Marshal(status)
}

func callMacOSStatus(ctx context.Context, client *control.ControlClient) (json.RawMessage, error) {
	raw, err := client.Call(ctx, "server.status", macOSStatusDetails)
	var response *wire.ResponseError
	if errors.As(err, &response) && response.Code == "bad_request" {
		return client.Call(ctx, "server.status", nil)
	}
	return raw, err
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

func renderServerStatusJSON(out io.Writer, raw json.RawMessage) error {
	if runtime.GOOS == "darwin" {
		var status map[string]json.RawMessage
		if err := json.Unmarshal(raw, &status); err != nil {
			return err
		}
		delete(status, "config")
		delete(status, "pairing")
		delete(status, "terminal_snapshots")
		return json.NewEncoder(out).Encode(status)
	}
	return renderAPIJSON(out, raw, false)
}

func renderServerStatus(out io.Writer, endpoint string, status statusReport) error {
	if status.You.Display != "" {
		if _, err := fmt.Fprintf(out, "you: %s over %s\n", status.You.Display, status.You.Transport); err != nil {
			return err
		}
	}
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
	started := status.Started
	if runtime.GOOS == "darwin" {
		if at, err := time.Parse(time.RFC3339Nano, started); err == nil {
			started = at.UTC().Format(time.RFC3339)
		}
	}
	_, err := fmt.Fprintf(out, "started: %s\nversion: %s\napi: revision %d (supports %d to %d)\nexit-empty: %t\nsessions: %d\n", started, status.Version, status.Revision, status.MinRevision, status.Revision, status.ExitEmpty, status.SessionCount)
	if err == nil && runtime.GOOS == "darwin" && status.Tailscale.State != "" {
		_, err = fmt.Fprintln(out, "tailscale:", status.Tailscale.State)
	}
	if err == nil && status.LogPath != "" {
		_, err = fmt.Fprintln(out, "log:", status.LogPath)
	}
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
