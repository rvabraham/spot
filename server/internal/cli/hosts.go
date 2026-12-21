package cli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"text/tabwriter"

	"github.com/rvabraham/spot/server/internal/devicepair"
	control "github.com/rvabraham/spot/server/internal/server/http"
	"github.com/spf13/cobra"
)

type hostRecord map[string]json.RawMessage

type hostsListHome struct {
	Label       string `json:"label"`
	Endpoint    string `json:"endpoint"`
	ThisMachine bool   `json:"this_machine"`
	Reached     bool   `json:"reached"`
}

type hostsListEntry struct {
	Host hostRecord `json:"host"`
	From string     `json:"from"`
	Held bool       `json:"held"`
}

type hostsListOutput struct {
	Home     hostsListHome    `json:"home"`
	Hosts    []hostsListEntry `json:"hosts"`
	Warnings []string         `json:"warnings"`
}

func (h hostRecord) field(name string) string {
	var out string
	_ = json.Unmarshal(h[name], &out)
	return out
}

func (h hostRecord) set(name string, value any) {
	h[name], _ = json.Marshal(value)
}

func (t *endpoint) newHostsCommand() *cobra.Command {
	var asJSON bool
	cmd := &cobra.Command{Use: "hosts", Args: cobra.NoArgs, RunE: func(cmd *cobra.Command, _ []string) error {
		return t.hostsList(cmd, asJSON)
	}}
	cmd.Flags().BoolVar(&asJSON, "json", false, "output hosts as JSON")
	cmd.AddCommand(t.newHostsListCommand(), t.newHostsAddCommand(), t.newHostsEditCommand(), t.newHostsRemoveCommand(), t.newHostsCheckCommand())
	return cmd
}

func (t *endpoint) newHostsListCommand() *cobra.Command {
	var asJSON bool
	cmd := &cobra.Command{Use: "list", Args: cobra.NoArgs, RunE: func(cmd *cobra.Command, _ []string) error {
		return t.hostsList(cmd, asJSON)
	}}
	cmd.Flags().BoolVar(&asJSON, "json", false, "output hosts as JSON")
	return cmd
}

func (t *endpoint) hostsList(cmd *cobra.Command, asJSON bool) error {
	items, err := t.readHosts(cmd)
	if err != nil {
		return err
	}
	if asJSON {
		target, _, err := t.hostsTarget()
		if err != nil {
			return err
		}
		return renderHostsJSON(cmd.OutOrStdout(), target.server, items)
	}
	return renderHosts(cmd.OutOrStdout(), items)
}

func (t *endpoint) readHosts(cmd *cobra.Command) ([]hostRecord, error) {
	root, err := serverStateRoot("")
	if err != nil {
		return nil, err
	}
	paired, err := devicepair.ListHosts(root)
	if err != nil {
		return nil, err
	}
	var response struct{ Hosts []hostRecord }
	target, home, err := t.hostsTarget()
	if err != nil {
		return nil, err
	}
	if socket, local := strings.CutPrefix(target.server, "unix://"); home.Endpoint != "" || t.server != "" && !t.inferredServer || os.Getenv("SPOT_SERVER") != "" || (local && socketExists(socket)) {
		if home.Endpoint != "" {
			err = target.replayPairedHosts(cmd, root, home)
			if err != nil && !errors.Is(err, errHomeUnreachable) {
				return nil, err
			}
			response.Hosts, err = target.configuredHomeHosts(cmd, root, home)
			if err != nil {
				return nil, err
			}
		} else {
			raw, err := target.callHostsStore(cmd, home, "hosts.list", nil)
			if err != nil {
				return nil, err
			}
			if err := json.Unmarshal(raw, &response); err != nil {
				return nil, err
			}
		}
	}
	for _, host := range paired {
		record := pairedHostRecord(host)
		i := slices.IndexFunc(response.Hosts, func(record hostRecord) bool {
			var endpoints []string
			_ = json.Unmarshal(record["endpoints"], &endpoints)
			return string(record["paired_here"]) != "true" && slices.Contains(endpoints, host.Endpoint()) ||
				strings.EqualFold(record.field("label"), host.Label)
		})
		if i >= 0 {
			response.Hosts[i] = record
		} else {
			response.Hosts = append(response.Hosts, record)
		}
	}
	return response.Hosts, nil
}

func pairedHostRecord(host devicepair.Host) hostRecord {
	record := hostRecord{}
	record.set("id", host.ID)
	record.set("label", host.Label)
	addresses := host.Endpoints
	if len(addresses) == 0 {
		addresses = []string{host.Endpoint()}
	}
	record.set("endpoints", addresses)
	record.set("source", "stored")
	record.set("paired_here", true)
	if host.AddedFrom != "" {
		record.set("added_from", host.AddedFrom)
	}
	if host.Icon != "" {
		record.set("icon", host.Icon)
	}
	return record
}

func (t *endpoint) syncPairedLabel(cmd *cobra.Command, root, label string) error {
	hosts, err := devicepair.ListHosts(root)
	if err != nil {
		return err
	}
	for _, host := range hosts {
		if strings.EqualFold(host.Label, label) {
			return t.syncPairedHost(cmd, root, pairedHostRecord(host), false)
		}
	}
	return os.ErrNotExist
}

func socketExists(path string) bool {
	info, err := os.Stat(path)
	return err == nil && info.Mode()&os.ModeSocket != 0
}

func renderHostsJSON(out io.Writer, endpoint string, items []hostRecord) error {
	view := hostsListOutput{
		Home:     hostsListHome{Endpoint: endpoint, ThisMachine: strings.HasPrefix(endpoint, "unix://"), Reached: true},
		Hosts:    make([]hostsListEntry, 0, len(items)),
		Warnings: []string{},
	}
	for _, item := range items {
		view.Hosts = append(view.Hosts, hostsListEntry{Host: item, From: "home"})
	}
	encoder := json.NewEncoder(out)
	encoder.SetIndent("", "  ")
	return encoder.Encode(view)
}

func renderHosts(out io.Writer, items []hostRecord) error {
	w := tabwriter.NewWriter(out, 0, 2, 2, ' ', 0)
	fmt.Fprintln(w, "LABEL\tENDPOINTS\tSOURCE")
	for _, item := range items {
		var endpoints []string
		_ = json.Unmarshal(item["endpoints"], &endpoints)
		for i, endpoint := range endpoints {
			if strings.HasPrefix(endpoint, "pair://") && string(item["paired_here"]) == "true" {
				endpoints[i] = "paired with this device"
			}
		}
		source := item.field("source")
		if source == "" {
			source = "stored"
		}
		fmt.Fprintf(w, "%s\t%s\t%s\n", item.field("label"), strings.Join(endpoints, ", "), source)
	}
	return w.Flush()
}

func (t *endpoint) newHostsAddCommand() *cobra.Command {
	var icon string
	cmd := &cobra.Command{Use: "add LABEL ENDPOINT...", Args: cobra.MinimumNArgs(2), RunE: func(cmd *cobra.Command, args []string) error {
		return t.hostsAdd(cmd, args[0], args[1:], icon)
	}}
	cmd.Flags().StringVar(&icon, "icon", "", "icon name")
	return cmd
}

func (t *endpoint) hostsAdd(cmd *cobra.Command, label string, endpoints []string, icon string) error {
	host := hostRecord{}
	host.set("label", label)
	host.set("endpoints", endpoints)
	if hostname, err := os.Hostname(); err == nil && hostname != "" {
		host.set("added_from", hostname)
	}
	if icon != "" {
		host.set("icon", icon)
	}
	return t.putHost(cmd, host)
}

func (t *endpoint) newHostsEditCommand() *cobra.Command {
	var label, icon string
	var endpoints []string
	cmd := &cobra.Command{Use: "edit LABEL", Args: cobra.ExactArgs(1), RunE: func(cmd *cobra.Command, args []string) error {
		return t.hostsEdit(cmd, args[0], label, icon, endpoints)
	}}
	cmd.Flags().StringVar(&label, "label", "", "new label")
	cmd.Flags().StringVar(&icon, "icon", "", "icon name")
	cmd.Flags().StringArrayVar(&endpoints, "endpoint", nil, "replacement endpoint")
	cmd.MarkFlagsOneRequired("label", "icon", "endpoint")
	return cmd
}

func (t *endpoint) hostsEdit(cmd *cobra.Command, selector, label, icon string, endpoints []string) error {
	host, err := t.findHost(cmd, selector)
	if err != nil {
		return err
	}
	if address := pairedHostAddress(host); address != "" {
		root, err := serverStateRoot("")
		if err != nil {
			return err
		}
		if !cmd.Flags().Changed("label") {
			label = host.field("label")
		}
		if !cmd.Flags().Changed("endpoint") || slices.Contains(endpoints, address) {
			if label != host.field("label") {
				existing, err := t.readHosts(cmd)
				if err != nil {
					return err
				}
				for _, other := range existing {
					if pairedHostAddress(other) != address && strings.EqualFold(other.field("label"), label) {
						return errors.New("host label already exists")
					}
				}
			}
			var newIcon *string
			if cmd.Flags().Changed("icon") {
				newIcon = &icon
			}
			var replacement []string
			if cmd.Flags().Changed("endpoint") {
				replacement = make([]string, 0, len(endpoints))
				for _, value := range endpoints {
					if value != address && !control.ValidHostEndpoint(value) {
						return fmt.Errorf("invalid host endpoint %q", value)
					}
					if !slices.Contains(replacement, value) {
						replacement = append(replacement, value)
					}
				}
			}
			if err := devicepair.EditHost(root, host.field("label"), label, newIcon, replacement); err != nil {
				return err
			}
			return t.syncPairedLabel(cmd, root, label)
		}
		if !cmd.Flags().Changed("icon") {
			icon = host.field("icon")
		}
		home, err := t.homeConnectConfig()
		if err != nil {
			return t.homeError(err)
		}
		if home.Endpoint != "" && (t.server == "" || t.inferredServer) {
			host.set("label", label)
			host.set("endpoints", endpoints)
			if icon == "" {
				delete(host, "icon")
			} else {
				host.set("icon", icon)
			}
			if err := t.syncPairedHost(cmd, root, host, false); err != nil {
				return err
			}
		} else {
			if err := t.hostsAdd(cmd, label, endpoints, icon); err != nil {
				return err
			}
		}
		return removeClientPairing(cmd, root, host.field("label"), false)
	}
	if cmd.Flags().Changed("label") {
		host.set("label", label)
	}
	if cmd.Flags().Changed("endpoint") {
		host.set("endpoints", endpoints)
	}
	if cmd.Flags().Changed("icon") {
		if icon == "" {
			delete(host, "icon")
		} else {
			host.set("icon", icon)
		}
	}
	return t.putHost(cmd, host)
}

func (t *endpoint) newHostsRemoveCommand() *cobra.Command {
	return &cobra.Command{Use: "remove LABEL", Args: cobra.ExactArgs(1), RunE: func(cmd *cobra.Command, args []string) error {
		return t.hostsRemove(cmd, args[0])
	}}
}

func (t *endpoint) hostsRemove(cmd *cobra.Command, label string) error {
	host, err := t.findHost(cmd, label)
	if err != nil {
		return err
	}
	if pairedHostAddress(host) != "" {
		root, err := serverStateRoot("")
		if err != nil {
			return err
		}
		if err := t.syncPairedHost(cmd, root, host, true); err != nil {
			return err
		}
		return removeClientPairing(cmd, root, host.field("label"), true)
	}
	raw, err := t.changeHost(cmd, "hosts.remove", host)
	if err != nil {
		return err
	}
	if raw == nil {
		return nil
	}
	var result struct{ Removed bool }
	if err := json.Unmarshal(raw, &result); err != nil {
		return err
	}
	if !result.Removed {
		return errors.New("host no longer exists")
	}
	return nil
}

func removeClientPairing(cmd *cobra.Command, root, label string, removed bool) error {
	if err := devicepair.RemoveHost(root, label); err != nil {
		return err
	}
	out := cmd.OutOrStdout()
	if removed {
		if _, err := fmt.Fprintf(out, "Removed %s.\n", label); err != nil {
			return err
		}
	}
	_, err := fmt.Fprintln(out, "This was a paired host. This device is now unpaired on the client. The server will still\nlist it as paired until it is removed there.")
	return err
}

func pairedHostAddress(host hostRecord) string {
	var endpoints []string
	if string(host["paired_here"]) == "true" && json.Unmarshal(host["endpoints"], &endpoints) == nil {
		for _, endpoint := range endpoints {
			if strings.HasPrefix(endpoint, "pair://") {
				return endpoint
			}
		}
	}
	return ""
}

func (t *endpoint) findHost(cmd *cobra.Command, label string) (hostRecord, error) {
	items, err := t.readHosts(cmd)
	if err != nil {
		return nil, err
	}
	for _, item := range items {
		if strings.EqualFold(item.field("label"), label) || (strings.HasPrefix(label, "pair://") && pairedHostAddress(item) == label) {
			return item, nil
		}
	}
	return nil, fmt.Errorf("host %q not found", label)
}

func (t *endpoint) putHost(cmd *cobra.Command, host hostRecord) error {
	_, err := t.changeHost(cmd, "hosts.put", host)
	return err
}

func (t *endpoint) changeHost(cmd *cobra.Command, method string, host hostRecord) (json.RawMessage, error) {
	target, home, err := t.hostsTarget()
	if err != nil {
		return nil, err
	}
	remove := method == "hosts.remove"
	var input any = map[string]hostRecord{"host": host}
	if remove {
		input = heldHostRemoval{ID: host.field("id")}
	} else if home.Endpoint != "" && host.field("id") == "" {
		if name, _ := os.Hostname(); name != "" {
			host.set("added_from", name)
		}
	}
	if home.Endpoint != "" && !remove && host.field("id") == "" {
		root, err := serverStateRoot("")
		if err != nil {
			return nil, err
		}
		if _, err := target.configuredHomeHosts(cmd, root, home); err != nil {
			return nil, err
		}
	}
	raw, err := json.Marshal(input)
	if err != nil {
		return nil, err
	}
	result, err := target.callHostsStore(cmd, home, method, raw)
	if home.Endpoint != "" && errors.Is(err, errHomeUnreachable) {
		return nil, t.holdHomeHost(cmd, home, host, remove)
	}
	return result, err
}

type hostsCheckJSONAttempt struct {
	Endpoint string `json:"endpoint"`
	Error    string `json:"error"`
}

type hostsCheckJSONHost struct {
	Label    string                  `json:"label"`
	ID       string                  `json:"id"`
	Status   string                  `json:"status"`
	Endpoint string                  `json:"endpoint,omitempty"`
	Detail   string                  `json:"detail,omitempty"`
	Attempts []hostsCheckJSONAttempt `json:"attempts,omitempty"`
}

type hostsCheckJSONOutput struct {
	Hosts []hostsCheckJSONHost `json:"hosts"`
}

func (t *endpoint) newHostsCheckCommand() *cobra.Command {
	var asJSON bool
	cmd := &cobra.Command{Use: "check [LABEL...]", Short: "Check which hosts are reachable", RunE: func(cmd *cobra.Command, args []string) error {
		return t.hostsCheck(cmd, args, asJSON)
	}}
	cmd.Flags().BoolVar(&asJSON, "json", false, "output the results as JSON")
	return cmd
}

func (t *endpoint) hostsCheck(cmd *cobra.Command, labels []string, asJSON bool) error {
	hosts, err := t.readHosts(cmd)
	if err != nil {
		return t.hostsError(err)
	}
	hosts = slices.DeleteFunc(hosts, func(host hostRecord) bool {
		return len(labels) > 0 && !slices.ContainsFunc(labels, func(label string) bool {
			return strings.EqualFold(host.field("label"), label)
		})
	})
	checks := t.hostStatus(cmd.Context(), hosts)
	if asJSON {
		return renderHostsCheckJSON(cmd.OutOrStdout(), checks)
	}
	return renderHostsCheck(cmd.OutOrStdout(), checks)
}

func (t *endpoint) hostsError(err error) error {
	return fmt.Errorf("reading the hosts: %w", err)
}

func (t *endpoint) hostStatus(ctx context.Context, hosts []hostRecord) []hostsCheckJSONHost {
	checks := make([]hostsCheckJSONHost, len(hosts))
	var wg sync.WaitGroup
	for i, host := range hosts {
		wg.Add(1)
		go func() {
			defer wg.Done()
			ctx, cancel := context.WithTimeout(ctx, t.timeout)
			defer cancel()
			checks[i] = t.checkHost(ctx, host)
		}()
	}
	wg.Wait()
	return checks
}

func (t *endpoint) checkHost(ctx context.Context, host hostRecord) hostsCheckJSONHost {
	report := hostsCheckJSONHost{Label: host.field("label"), ID: host.field("id"), Status: "not reachable from here"}
	var endpoints []string
	_ = json.Unmarshal(host["endpoints"], &endpoints)
	// ? The fixture tries each stored endpoint in order and does not persist address preference.
	for _, address := range endpoints {
		probe := *t
		probe.server = hostControlEndpoint(address)
		raw, err := probe.invokeAPI(ctx, "", "server.status", nil)
		var status statusReport
		if err == nil {
			err = json.Unmarshal(raw, &status)
			if err == nil && status.Instance == "" {
				err = errors.New("missing Spot server instance ID")
			}
		}
		if err == nil {
			report.Status, report.Endpoint, report.Detail = "reachable", address, ""
			if previous := host.field("host_id"); previous != "" && status.Host != "" && !status.matchesHost(previous) {
				report.Detail = "the endpoint now leads to a different host"
			}
			break
		}
		report.Attempts = append(report.Attempts, hostsCheckJSONAttempt{Endpoint: address, Error: err.Error()})
		if strings.Contains(err.Error(), "expected handshake response status code") || raw != nil {
			report.Status, report.Endpoint, report.Detail = "down", address, err.Error()
		} else if report.Detail == "" {
			report.Detail = err.Error()
		}
	}
	return report
}

func hostControlEndpoint(address string) string {
	if filepath.IsAbs(address) {
		return "unix://" + address
	}
	if !strings.Contains(address, "://") {
		if _, _, err := net.SplitHostPort(address); err == nil {
			return "http://" + address
		}
	}
	return address
}

func renderHostsCheck(out io.Writer, checks []hostsCheckJSONHost) error {
	if len(checks) == 0 {
		_, err := fmt.Fprintln(out, "No hosts. Add one with: spot hosts add LABEL ENDPOINT")
		return err
	}
	w := tabwriter.NewWriter(out, 0, 2, 2, ' ', 0)
	fmt.Fprintln(w, "LABEL\tSTATUS\tENDPOINT\tDETAIL")
	for _, check := range checks {
		fmt.Fprintf(w, "%s\t%s\t%s\t%s\n", check.Label, check.Status, check.Endpoint, check.Detail)
	}
	return w.Flush()
}

func renderHostsCheckJSON(out io.Writer, checks []hostsCheckJSONHost) error {
	return json.NewEncoder(out).Encode(hostsCheckJSONOutput{Hosts: checks})
}

func renderWarnings(out io.Writer, warnings []string) error {
	for _, warning := range warnings {
		if _, err := fmt.Fprintln(out, "warning:", warning); err != nil {
			return err
		}
	}
	return nil
}
