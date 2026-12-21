package cli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"reflect"
	"runtime"
	"slices"
	"strings"

	control "github.com/rvabraham/spot/server/internal/server/http"
	"github.com/spf13/cobra"
)

func (t *endpoint) newServerDevicePolicyCommand() *cobra.Command {
	var check, asJSON bool
	cmd := &cobra.Command{Use: "device-policy", Short: "Show the device policy on this machine.", Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if runtime.GOOS != "linux" && runtime.GOOS != "darwin" {
				return errors.New("reading Spot device policy is only supported on Linux and macOS")
			}
			report := currentDevicePolicy()
			if check {
				report.Server = t.checkDevicePolicy(cmd, report)
			}
			if asJSON {
				enc := json.NewEncoder(cmd.OutOrStdout())
				enc.SetIndent("", "  ")
				if err := enc.Encode(report); err != nil {
					return err
				}
			} else if err := renderDevicePolicy(cmd.OutOrStdout(), report); err != nil {
				return err
			}
			for _, store := range report.Stores {
				if store.State == "untrusted" {
					return fmt.Errorf("the device policy at %s cannot be trusted, so every feature it covers is locked", store.Location)
				}
			}
			if report.Server != nil && !report.Server.Applies {
				return errors.New("the server does not apply the device policy")
			}
			return nil
		}}
	cmd.Flags().BoolVar(&check, "check", false, "also check that the running server applies the policy")
	cmd.Flags().BoolVar(&asJSON, "json", false, "output the policy as JSON")
	return cmd
}

func (t *endpoint) checkDevicePolicy(cmd *cobra.Command, local policyReport) *policyServer {
	result := &policyServer{Endpoint: t.server, Problems: []string{}}
	if !strings.HasPrefix(t.server, "unix://") {
		result.Problems = append(result.Problems, "--check requires a local Unix socket")
		return result
	}
	ctx, cancel := context.WithTimeout(cmd.Context(), t.timeout)
	defer cancel()
	client, err := t.connect(ctx)
	if err != nil {
		if missingServerSocket(err) && !cmd.Flags().Changed("server") {
			result.Applies = true
		} else {
			result.Problems = append(result.Problems, err.Error())
		}
		return result
	}
	defer client.Close()
	result.Running = true
	raw, err := client.Call(ctx, "server.version", nil)
	var version versionInfo
	if err == nil {
		err = json.Unmarshal(raw, &version)
	}
	if err != nil {
		result.Problems = append(result.Problems, err.Error())
		return result
	}
	result.Version = version.Version
	if !client.HasFeature("device_policy") {
		result.Problems = append(result.Problems, "the running server does not support device policy")
		return result
	}
	if runtime.GOOS == "darwin" {
		raw, err = callMacOSStatus(ctx, client)
	} else {
		raw, err = client.Call(ctx, "server.status", nil)
	}
	var status struct {
		Policy *devicePolicy `json:"device_policy"`
	}
	if err == nil {
		err = json.Unmarshal(raw, &status)
	}
	if err != nil {
		result.Problems = append(result.Problems, err.Error())
		return result
	}
	if local.Managed || status.Policy != nil && runtime.GOOS == "darwin" {
		expected := local.serverReport()
		result.Applies = reflect.DeepEqual(status.Policy, &expected)
	} else {
		result.Applies = status.Policy == nil
	}
	if !result.Applies {
		result.Problems = append(result.Problems, "the running server has not applied the current device policy; restart it")
	}
	return result
}

func renderDevicePolicy(out io.Writer, report policyReport) error {
	var text strings.Builder
	policy := "none"
	if report.Managed {
		policy = "managed"
		if report.ManagedBy != "" {
			policy += " by " + report.ManagedBy
		}
	}
	fmt.Fprintf(&text, "policy: %s\n", policy)
	for _, feature := range []struct {
		name string
		rule policyDecision
	}{
		{"remote access", report.Remote}, {"tailscale", report.Tailscale}, {"anonymous listeners", report.Anonymous},
		{"pairing", report.Pairing}, {"network plugins", report.Plugins},
	} {
		value := "allowed"
		if !feature.rule.Allowed {
			value = "locked: " + feature.rule.Reason
		}
		fmt.Fprintf(&text, "%s: %s\n", feature.name, value)
	}
	origins := "any"
	if !report.Origins.Any && report.Origins.Patterns != nil {
		origins = "none"
		if len(*report.Origins.Patterns) > 0 {
			origins = strings.Join(*report.Origins.Patterns, ", ")
		}
		origins += ": " + report.Origins.Reason
	}
	fmt.Fprintf(&text, "websocket origins: %s\n", origins)
	for _, store := range report.Stores {
		scope := ""
		switch store.Scope {
		case "system":
			scope = " (whole Mac)"
		case "user":
			scope = " (this user only)"
		}
		fmt.Fprintf(&text, "store: %s %s%s: %s\n", store.Kind, store.Location, scope, store.State)
	}
	for _, warning := range report.Warnings {
		fmt.Fprintf(&text, "warning: %s\n", warning)
	}
	if report.Server != nil {
		switch {
		case !report.Server.Applies:
			fmt.Fprintln(&text, "server: does not apply the policy")
		case !report.Server.Running:
			fmt.Fprintln(&text, "server: not running")
		default:
			fmt.Fprintln(&text, "server: applies the policy")
		}
		for _, problem := range report.Server.Problems {
			fmt.Fprintf(&text, "server problem: %s\n", problem)
		}
	}
	_, err := io.WriteString(out, text.String())
	return err
}

func (r policyReport) serverReport() devicePolicy {
	value := r.devicePolicy
	if runtime.GOOS == "darwin" && !value.Managed {
		value.Stores = nil
	}
	value.Stores = slices.Clone(value.Stores)
	for i := range value.Stores {
		value.Stores[i].Policy = nil
	}
	return value
}

type disabledPolicySetting struct {
	Setting string `json:"setting"`
	Name    string `json:"name"`
	Source  string `json:"source"`
	Cause   string `json:"cause"`
	Key     string `json:"key,omitempty"`
	Store   string `json:"store"`
	Reason  string `json:"reason"`
}

func installPolicyStatus(handler *control.Control, policy policyReport, disabled []disabledPolicySetting) {
	if !policy.Managed && runtime.GOOS != "darwin" {
		return
	}
	status := handler.Methods["server.status"]
	handler.Methods["server.status"] = func(ctx context.Context, args json.RawMessage) (any, error) {
		result, err := status(ctx, args)
		if err != nil {
			return nil, err
		}
		if runtime.GOOS == "darwin" {
			var options struct {
				LocalDetails bool `json:"local_details"`
			}
			if len(args) == 0 || json.Unmarshal(args, &options) != nil || !options.LocalDetails {
				return result, nil
			}
		}
		report := result.(map[string]any)
		report["device_policy"] = struct {
			devicePolicy
			Disabled  []disabledPolicySetting `json:"disabled,omitempty"`
			Untrusted bool                    `json:"untrusted,omitempty"`
		}{policy.serverReport(), disabled, runtime.GOOS == "darwin" && policy.Remote.Cause == "untrusted"}
		return report, nil
	}
}

func (l *serverListeners) applyDevicePolicy(policy policyReport, logger *slog.Logger) []disabledPolicySetting {
	var disabled []disabledPolicySetting
	warn := func(setting, source, name, cause, key, store, reason string) {
		message := source
		if source != name {
			message += " " + name
		}
		logger.Warn("the device policy turned off "+message, "reason", reason)
		if runtime.GOOS == "darwin" {
			disabled = append(disabled, disabledPolicySetting{setting, name, source, cause, key, store, reason})
		}
	}
	if !policy.Anonymous.Allowed {
		decision := policy.Anonymous
		if l.anonymous {
			warn("allow_anonymous", "--allow-anonymous", "--allow-anonymous", decision.Cause, decision.Key, decision.Store, decision.Reason)
			l.anonymous = false
		}
		l.extra = slices.DeleteFunc(l.extra, func(endpoint string) bool {
			if strings.HasPrefix(endpoint, "http://") {
				warn("allow_anonymous", "--extra-listen", endpoint, decision.Cause, decision.Key, decision.Store, decision.Reason)
				return true
			}
			return false
		})
	}
	if !policy.Origins.Any && policy.Origins.Patterns != nil {
		l.origins = slices.DeleteFunc(l.origins, func(pattern string) bool {
			if slices.ContainsFunc(*policy.Origins.Patterns, func(allowed string) bool { return strings.EqualFold(allowed, pattern) }) {
				return false
			}
			warn("websocket_origins", "--websocket-origin-pattern", pattern, policy.Origins.Cause, "", policy.Origins.Store, policy.Origins.Reason)
			return true
		})
	}
	return disabled
}
