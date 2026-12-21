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
	"strings"

	"github.com/rvabraham/spot/server/internal/buildversion"
	"golang.org/x/mod/semver"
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
	Scope    string                     `json:"scope,omitempty"`
	Policy   map[string]json.RawMessage `json:"policy,omitempty"`
	Error    string                     `json:"error,omitempty"`
}

type devicePolicy struct {
	Managed   bool           `json:"managed"`
	ManagedBy string         `json:"managed_by,omitempty"`
	Minimum   string         `json:"minimum_version,omitempty"`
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
	file := policyStore{Kind: "file", Location: devicePolicyPath}
	report := parsePolicyStore(file, raw, err)
	if runtime.GOOS == "darwin" {
		store, raw, err := readProfilePolicy()
		report.merge(parsePolicyStore(store, raw, err))
	}
	report.applyRemoteRestriction()
	return report
}

func parseDevicePolicy(raw []byte, readErr error) policyReport {
	report := parsePolicyStore(policyStore{Kind: "file", Location: devicePolicyPath}, raw, readErr)
	report.applyRemoteRestriction()
	return report
}

func parsePolicyStore(source policyStore, raw []byte, readErr error) policyReport {
	path := source.Location
	source.State = "absent"
	allowed := policyDecision{Allowed: true}
	report := policyReport{
		devicePolicy: devicePolicy{Remote: allowed, Tailscale: allowed, Anonymous: allowed, Pairing: allowed, Plugins: allowed,
			Origins: policyOrigins{Any: true}, Stores: []policyStore{source}},
		Version: systemWorldEnv{}.Version().Version, Warnings: []string{},
	}
	if errors.Is(readErr, os.ErrNotExist) {
		return report
	}
	report.Managed = true
	store := &report.Stores[0]
	fail := func(err error) policyReport {
		store.State, store.Error = "untrusted", err.Error()
		store.Policy, report.ManagedBy = nil, ""
		report.lock(policyDecision{Cause: "untrusted", Store: path,
			Reason: fmt.Sprintf("the device policy at %s cannot be trusted: %v", path, err)})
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
		if runtime.GOOS == "darwin" && len(fields["version"]) != 0 {
			return fail(policyValueError("version is %s, but this version of Spot reads only version 1", fields["version"]))
		}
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
				if runtime.GOOS == "darwin" {
					return fail(policyValueError("%s must be true or false, not %s", key, policyJSONType(value)))
				}
				return fail(invalid)
			}
			if !*enabled {
				*target = policyDecision{Cause: "key", Key: key, Store: path,
					Reason: fmt.Sprintf("%s is false in the device policy at %s", key, path)}
			}
			continue
		}
		switch key {
		case "version":
		case "managed_by", "minimum_version":
			var text *string
			if json.Unmarshal(value, &text) != nil || text == nil {
				if runtime.GOOS == "darwin" {
					return fail(policyValueError("%s must be a string, not %s", key, policyJSONType(value)))
				}
				return fail(invalid)
			}
			if key == "managed_by" {
				report.ManagedBy = *text
			} else {
				if runtime.GOOS == "darwin" && !semver.IsValid(policySemver(*text)) {
					return fail(policyValueError("minimum_version %q is not a version such as \"1.1.0\"", *text))
				}
				if *text == "" {
					return fail(errors.New("minimum_version must not be empty"))
				}
				minimum = *text
			}
		case "websocket_origins":
			var list []json.RawMessage
			if json.Unmarshal(value, &list) != nil || list == nil {
				if runtime.GOOS == "darwin" {
					return fail(policyValueError("%s must be a list of strings, not %s", key, policyJSONType(value)))
				}
				return fail(invalid)
			}
			patterns := make([]string, 0, len(list))
			for i, entry := range list {
				var pattern *string
				if json.Unmarshal(entry, &pattern) != nil || pattern == nil {
					if runtime.GOOS == "darwin" {
						return fail(policyValueError("%s[%d] must be a string, not %s", key, i, policyJSONType(entry)))
					}
					return fail(invalid)
				}
				patterns = append(patterns, *pattern)
			}
			report.Origins = policyOrigins{Patterns: &patterns, Cause: "key", Store: path,
				Reason: "websocket_origins limits browser origins in the device policy at " + path}
		default:
			report.Warnings = append(report.Warnings, fmt.Sprintf(
				"the device policy at %s has the key %q, which this version of Spot does not know and ignores (the policy may be written for a newer Spot)", path, key))
			delete(fields, key)
		}
	}
	if minimum != "" {
		decision := policyDecision{Cause: "minimum_version", Key: "minimum_version", Store: path,
			Reason: fmt.Sprintf("this development build does not meet the minimum version %s in the device policy at %s", minimum, path)}
		if runtime.GOOS != "darwin" {
			report.lock(decision)
		} else {
			report.Minimum = minimum
			version := buildversion.Or("")
			if semver.Compare(policySemver(version), policySemver(minimum)) < 0 {
				decision.Key = ""
				if version != "" {
					decision.Reason = fmt.Sprintf("the device policy at %s requires Spot %s or newer, but this is Spot %s (upgrade Spot to turn these features on)", path, minimum, version)
				}
				report.lock(decision)
			}
		}
	}
	return report
}

func (r *policyReport) lock(decision policyDecision) {
	r.Remote, r.Tailscale, r.Anonymous, r.Pairing, r.Plugins = decision, decision, decision, decision, decision
	r.Origins = policyOrigins{Patterns: &[]string{}, Cause: decision.Cause, Store: decision.Store, Reason: decision.Reason}
}

func (r *policyReport) applyRemoteRestriction() {
	if r.Remote.Allowed {
		return
	}
	for _, feature := range []*policyDecision{&r.Tailscale, &r.Anonymous, &r.Pairing, &r.Plugins} {
		if runtime.GOOS != "darwin" || feature.Allowed {
			*feature = r.Remote
		}
	}
}

func (r *policyReport) merge(other policyReport) {
	higherMinimum := semver.Compare(policySemver(r.Minimum), policySemver(other.Minimum)) < 0
	if higherMinimum {
		r.Minimum = other.Minimum
	}
	r.Managed = r.Managed || other.Managed
	if r.ManagedBy == "" {
		r.ManagedBy = other.ManagedBy
	}
	r.Stores = append(r.Stores, other.Stores...)
	r.Warnings = append(r.Warnings, other.Warnings...)
	if r.Remote.Cause == "untrusted" {
		return
	}
	if other.Remote.Cause == "untrusted" {
		r.lock(other.Remote)
		return
	}
	if r.Remote.Cause == "minimum_version" {
		if other.Remote.Cause == "minimum_version" && higherMinimum {
			r.lock(other.Remote)
		}
		return
	}
	if other.Remote.Cause == "minimum_version" {
		r.lock(other.Remote)
		return
	}
	for _, pair := range []struct {
		first  *policyDecision
		second policyDecision
	}{
		{&r.Remote, other.Remote}, {&r.Tailscale, other.Tailscale},
		{&r.Anonymous, other.Anonymous}, {&r.Pairing, other.Pairing}, {&r.Plugins, other.Plugins},
	} {
		if pair.first.Allowed && !pair.second.Allowed {
			*pair.first = pair.second
		}
	}
	if r.Origins.Any {
		r.Origins = other.Origins
	} else if !other.Origins.Any {
		patterns := slices.DeleteFunc(append([]string{}, (*r.Origins.Patterns)...), func(pattern string) bool {
			return !slices.ContainsFunc(*other.Origins.Patterns, func(allowed string) bool { return strings.EqualFold(allowed, pattern) })
		})
		r.Origins.Patterns = &patterns
	}
}

func policyJSONType(raw json.RawMessage) string {
	switch raw[0] {
	case '"':
		return "a string"
	case '{':
		return "an object"
	case '[':
		return "an array"
	case 'n':
		return "null"
	case 't', 'f':
		return "true or false"
	default:
		return "a number"
	}
}

func policyValueError(format string, args ...any) error {
	return fmt.Errorf(format+" (the policy may be written for a different version of Spot)", args...)
}

func policySemver(version string) string {
	return "v" + strings.TrimPrefix(version, "v")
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
