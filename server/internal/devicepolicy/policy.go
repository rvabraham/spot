package devicepolicy

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"runtime/debug"
	"slices"
	"strings"

	"github.com/tailscale/hujson"
	"golang.org/x/mod/semver"
)

type Policy struct {
	Version        int       `json:"version"`
	MinimumVersion string    `json:"minimum_version"`
	ManagedBy      string    `json:"managed_by"`
	Remote         *bool     `json:"allow_remote_access"`
	Tailscale      *bool     `json:"allow_tailscale"`
	Pairing        *bool     `json:"allow_pairing"`
	Anonymous      *bool     `json:"allow_anonymous"`
	Origins        *[]string `json:"websocket_origins"`
	path           string
	err            error
	buildVersion   string
}

func Current() Policy {
	switch runtime.GOOS {
	case "linux":
		return load("/etc/spot/device-policy.jsonc")
	case "freebsd":
		return load("/usr/local/etc/spot/device-policy.jsonc")
	case "darwin":
		return load("/Library/Application Support/spot/device-policy.jsonc")
	default:
		return Policy{}
	}
}

func load(path string) Policy {
	p := Policy{path: path}
	if build, ok := debug.ReadBuildInfo(); ok {
		p.buildVersion = build.Main.Version
	}
	p.err = func() error {
		file, err := os.Lstat(path)
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		if err != nil {
			return err
		}
		dir, err := os.Lstat(filepath.Dir(path))
		if err != nil {
			return err
		}
		if !file.Mode().IsRegular() || !dir.IsDir() || !adminOwned(file) || !adminOwned(dir) {
			return errors.New("policy file and directory must be owned by root and not writable by other users")
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		return p.decode(data)
	}()
	return p
}

func (p *Policy) decode(data []byte) error {
	data, err := hujson.Standardize(data)
	if err != nil {
		return err
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(data, &fields); err != nil {
		return err
	}
	for _, name := range []string{"allow_remote_access", "allow_tailscale", "allow_pairing", "allow_anonymous", "websocket_origins", "minimum_version"} {
		if raw, ok := fields[name]; ok && string(raw) == "null" {
			return fmt.Errorf("%s must not be null", name)
		}
	}
	if err := json.Unmarshal(data, p); err != nil {
		return err
	}
	if p.Version != 1 {
		return errors.New("expected device policy version 1")
	}
	if _, set := fields["minimum_version"]; set && releaseVersion(p.MinimumVersion) == "" {
		return errors.New("minimum_version must be a semantic version")
	}
	return nil
}

func releaseVersion(version string) string {
	version = "v" + strings.TrimPrefix(version, "v")
	if !semver.IsValid(version) ||
		strings.Count(strings.SplitN(strings.SplitN(version, "-", 2)[0], "+", 2)[0], ".") != 2 {
		return ""
	}
	return version
}

func (p Policy) minimumRestriction() error {
	if p.err != nil {
		return fmt.Errorf("invalid device policy at %s: %w", p.path, p.err)
	}
	if p.MinimumVersion != "" {
		version := releaseVersion(p.buildVersion)
		if version == "" {
			return fmt.Errorf("the device policy at %s requires Spot %s or newer, but this Spot build has no release version (upgrade Spot to turn these features on)", p.path, p.MinimumVersion)
		}
		if semver.Compare(version, releaseVersion(p.MinimumVersion)) < 0 {
			return fmt.Errorf("the device policy at %s requires Spot %s or newer, but this is Spot %s (upgrade Spot to turn these features on)", p.path, p.MinimumVersion, strings.TrimPrefix(p.buildVersion, "v"))
		}
	}
	return nil
}

func (p Policy) restriction(name string, value *bool) error {
	if err := p.minimumRestriction(); err != nil {
		return err
	}
	if p.Remote != nil && !*p.Remote {
		name, value = "allow_remote_access", p.Remote
	}
	if value != nil && !*value {
		return fmt.Errorf("%s is false in the device policy at %s", name, p.path)
	}
	return nil
}

func (p Policy) AllowTailscale() error { return p.restriction("allow_tailscale", p.Tailscale) }
func (p Policy) AllowPairing() error   { return p.restriction("allow_pairing", p.Pairing) }
func (p Policy) AllowAnonymous() error { return p.restriction("allow_anonymous", p.Anonymous) }

func (p Policy) FilterOrigins(patterns []string) []string {
	if p.minimumRestriction() != nil {
		return nil
	}
	if p.Origins == nil {
		return patterns
	}
	var allowed []string
	for _, pattern := range patterns {
		if slices.ContainsFunc(*p.Origins, func(value string) bool { return strings.EqualFold(value, pattern) }) {
			allowed = append(allowed, pattern)
		}
	}
	return allowed
}
