package cli

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"runtime"
	"slices"
)

var devicePolicyPath = func() string {
	if runtime.GOOS == "darwin" {
		return "/Library/Application Support/spot/device-policy.jsonc"
	}
	return "/etc/spot/device-policy.jsonc"
}()

type policyDecision struct {
	Allowed bool   `json:"allowed"`
	Cause   string `json:"cause,omitempty"`
	Key     string `json:"key,omitempty"`
	Store   string `json:"store,omitempty"`
	Reason  string `json:"reason,omitempty"`
}

type policyOrigins struct {
	Any      bool      `json:"any"`
	Patterns *[]string `json:"patterns,omitempty"`
	Cause    string    `json:"cause,omitempty"`
	Store    string    `json:"store,omitempty"`
	Reason   string    `json:"reason,omitempty"`
}

type policyStore struct {
	Kind     string                     `json:"kind"`
	Location string                     `json:"location"`
	State    string                     `json:"state"`
	Policy   map[string]json.RawMessage `json:"policy,omitempty"`
	Error    string                     `json:"error,omitempty"`
}

type devicePolicy struct {
	Managed   bool           `json:"managed"`
	ManagedBy string         `json:"managed_by,omitempty"`
	Remote    policyDecision `json:"remote_access"`
	Tailscale policyDecision `json:"tailscale"`
	Anonymous policyDecision `json:"anonymous"`
	Pairing   policyDecision `json:"pairing"`
	Plugins   policyDecision `json:"network_plugins"`
	Origins   policyOrigins  `json:"websocket_origins"`
	Stores    []policyStore  `json:"stores,omitempty"`
}

type policyReport struct {
	devicePolicy
	Version  string        `json:"rex_version"`
	Warnings []string      `json:"warnings"`
	Server   *policyServer `json:"server,omitempty"`
}

type policyServer struct {
	Running  bool     `json:"running"`
	Endpoint string   `json:"endpoint,omitempty"`
	Version  string   `json:"rex_version,omitempty"`
	Applies  bool     `json:"applies_policy"`
	Problems []string `json:"problems"`
}

func currentDevicePolicy() policyReport {
	raw, err := readPolicyFile(devicePolicyPath)
	return parseDevicePolicy(raw, err)
}

func parseDevicePolicy(raw []byte, readErr error) policyReport {
	allowed := policyDecision{Allowed: true}
	report := policyReport{
		devicePolicy: devicePolicy{Remote: allowed, Tailscale: allowed, Anonymous: allowed, Pairing: allowed, Plugins: allowed,
			Origins: policyOrigins{Any: true}, Stores: []policyStore{{Kind: "file", Location: devicePolicyPath, State: "absent"}}},
		Version: systemWorldEnv{}.Version().Version, Warnings: []string{},
	}
	if errors.Is(readErr, os.ErrNotExist) {
		return report
	}
	report.Managed = true
	store := &report.Stores[0]
	fail := func(err error) policyReport {
		store.State, store.Error = "untrusted", err.Error()
		report.lock(policyDecision{Cause: "untrusted", Store: devicePolicyPath,
			Reason: fmt.Sprintf("the device policy at %s cannot be trusted: %v", devicePolicyPath, err)})
		return report
	}
	if readErr != nil {
		return fail(readErr)
	}
	var fields map[string]json.RawMessage
	raw, err := stripPolicyComments(raw)
	if err != nil {
		return fail(err)
	}
	fields, err = decodePolicyFields(raw)
	if err != nil {
		return fail(err)
	}
	if !bytes.Equal(fields["version"], []byte("1")) {
		return fail(errors.New("device policy version must be 1"))
	}
	store.State, store.Policy = "valid", fields
	decisions := map[string]*policyDecision{
		"allow_remote_access": &report.Remote, "allow_tailscale": &report.Tailscale, "allow_anonymous": &report.Anonymous,
		"allow_pairing": &report.Pairing, "allow_network_plugins": &report.Plugins,
	}
	var minimum string
	for _, key := range slices.Sorted(maps.Keys(fields)) {
		value := fields[key]
		invalid := fmt.Errorf("%s has the wrong type", key)
		if target, ok := decisions[key]; ok {
			var enabled *bool
			if json.Unmarshal(value, &enabled) != nil || enabled == nil {
				return fail(invalid)
			}
			if !*enabled {
				*target = policyDecision{Cause: "key", Key: key, Store: devicePolicyPath,
					Reason: fmt.Sprintf("%s is false in the device policy at %s", key, devicePolicyPath)}
			}
			continue
		}
		switch key {
		case "version":
		case "managed_by", "minimum_version":
			var text *string
			if json.Unmarshal(value, &text) != nil || text == nil {
				return fail(invalid)
			}
			if key == "managed_by" {
				report.ManagedBy = *text
			} else {
				if *text == "" {
					return fail(errors.New("minimum_version must not be empty"))
				}
				minimum = *text
			}
		case "websocket_origins":
			var list []*string
			if json.Unmarshal(value, &list) != nil || list == nil {
				return fail(invalid)
			}
			patterns := make([]string, 0, len(list))
			for _, pattern := range list {
				if pattern == nil {
					return fail(invalid)
				}
				patterns = append(patterns, *pattern)
			}
			report.Origins = policyOrigins{Patterns: &patterns, Cause: "key", Store: devicePolicyPath,
				Reason: "websocket_origins limits browser origins in the device policy at " + devicePolicyPath}
		default:
			report.Warnings = append(report.Warnings, fmt.Sprintf(
				"the device policy at %s has the key %q, which this version of Spot does not know and ignores (the policy may be written for a newer Spot)", devicePolicyPath, key))
			delete(fields, key)
		}
	}
	if minimum != "" {
		// Development builds have no release version and cannot satisfy a version floor.
		report.lock(policyDecision{Cause: "minimum_version", Key: "minimum_version", Store: devicePolicyPath,
			Reason: fmt.Sprintf("this development build does not meet the minimum version %s in the device policy at %s", minimum, devicePolicyPath)})
	} else if !report.Remote.Allowed {
		report.Tailscale, report.Anonymous, report.Pairing, report.Plugins = report.Remote, report.Remote, report.Remote, report.Remote
	}
	return report
}

func (r *policyReport) lock(decision policyDecision) {
	r.Remote, r.Tailscale, r.Anonymous, r.Pairing, r.Plugins = decision, decision, decision, decision, decision
	r.Origins = policyOrigins{Patterns: &[]string{}, Cause: decision.Cause, Store: decision.Store, Reason: decision.Reason}
	if r.Stores[0].State == "untrusted" {
		r.ManagedBy, r.Stores[0].Policy = "", nil
	}
}

func stripPolicyComments(raw []byte) ([]byte, error) {
	stripped := bytes.Clone(raw)
	inString, escaped := false, false
	for i := 0; i < len(stripped); i++ {
		c := stripped[i]
		if inString {
			if !escaped && c == '"' {
				inString = false
			}
			escaped = c == '\\' && !escaped
			continue
		}
		switch c {
		case '"':
			inString = true
		case '/':
			if i+1 >= len(stripped) {
				continue
			}
			switch stripped[i+1] {
			case '/':
				for ; i < len(stripped) && stripped[i] != '\n'; i++ {
					stripped[i] = ' '
				}
			case '*':
				end := bytes.Index(stripped[i+2:], []byte("*/"))
				if end < 0 {
					return nil, errors.New("unterminated device policy comment")
				}
				end += i + 4
				for ; i < end; i++ {
					stripped[i] = ' '
				}
				i--
			}
		}
	}
	inString, escaped = false, false
	var prev byte
	for i, c := range stripped {
		if inString {
			if !escaped && c == '"' {
				inString = false
				prev = c
			}
			escaped = c == '\\' && !escaped
			continue
		}
		if c == '"' {
			inString = true
		} else if c == ',' {
			next := bytes.TrimLeft(stripped[i+1:], " \n\r\t")
			if len(next) > 0 && (next[0] == '}' || next[0] == ']') && prev != ',' && prev != '{' && prev != '[' {
				stripped[i] = ' '
			}
		}
		if c != ' ' && c != '\n' && c != '\r' && c != '\t' {
			prev = c
		}
	}
	return stripped, nil
}

func decodePolicyFields(raw []byte) (map[string]json.RawMessage, error) {
	if !json.Valid(raw) {
		return nil, errors.New("invalid device policy JSON")
	}
	d := json.NewDecoder(bytes.NewReader(raw))
	if opening, _ := d.Token(); opening != json.Delim('{') {
		return nil, errors.New("device policy must be a JSON object")
	}
	fields := map[string]json.RawMessage{}
	for d.More() {
		token, err := d.Token()
		if err != nil {
			return nil, err
		}
		key := token.(string)
		if _, duplicate := fields[key]; duplicate {
			return nil, fmt.Errorf("duplicate device policy key %q", key)
		}
		var value json.RawMessage
		if err := d.Decode(&value); err != nil {
			return nil, err
		}
		fields[key] = value
	}
	return fields, nil
}
