package terminal

import (
	"bytes"
	"encoding/json"
	"fmt"
	"maps"
	"math"
	"runtime"
	"slices"
	"strconv"
	"strings"
)

type EnvValue struct {
	Value   string
	Unset   bool
	invalid json.RawMessage
}

func (v EnvValue) MarshalJSON() ([]byte, error) {
	if len(v.invalid) != 0 {
		return v.invalid, nil
	}
	if v.Unset {
		return []byte("null"), nil
	}
	return json.Marshal(v.Value)
}

func (v *EnvValue) UnmarshalJSON(data []byte) error {
	*v = EnvValue{}
	data = bytes.TrimSpace(data)
	switch {
	case bytes.Equal(data, []byte("null")), bytes.Equal(data, []byte("false")):
		v.Unset = true
	case len(data) > 0 && data[0] == '"':
		return json.Unmarshal(data, &v.Value)
	case len(data) > 0 && (data[0] == '-' || (data[0] >= '0' && data[0] <= '9')):
		if number, err := strconv.ParseFloat(string(data), 64); err == nil {
			v.Value = formatEnvNumber(number)
			return nil
		}
		fallthrough
	default:
		v.invalid = bytes.Clone(data)
	}
	return nil
}

func formatEnvNumber(number float64) string {
	if number == 0 {
		return "0"
	}
	if math.Trunc(number) == number {
		return strconv.FormatFloat(number, 'f', -1, 64)
	}
	return strconv.FormatFloat(number, 'g', -1, 64)
}

type EnvVars map[string]EnvValue

func ParseEnvVars(items []string, lookup func(string) (string, bool)) (EnvVars, error) {
	if len(items) == 0 {
		return nil, nil
	}
	env := make(EnvVars, len(items))
	for _, item := range items {
		name, value, assigned := strings.Cut(item, "=")
		if name == "" {
			return nil, fmt.Errorf("empty environment variable name")
		}
		if strings.ContainsRune(item, 0) {
			return nil, fmt.Errorf("environment variable %q contains NUL", name)
		}
		if !assigned {
			var found bool
			if value, found = lookup(name); !found {
				return nil, fmt.Errorf("environment variable %q is not set", name)
			}
		}
		env.Set(name, value)
	}
	return env, nil
}

func (v EnvVars) Set(name, value string) { v[name] = EnvValue{Value: value} }

func (v EnvVars) Unset(name string) { v[name] = EnvValue{Unset: true} }

func (v EnvVars) validate() error {
	for name, value := range v {
		switch {
		case name == "":
			return fmt.Errorf("environment variable name is empty")
		case strings.ContainsAny(name, "=\x00"):
			return fmt.Errorf("invalid environment variable name %q", name)
		case len(value.invalid) != 0:
			kind := "an unsupported value"
			switch value.invalid[0] {
			case '[':
				kind = "an array"
			case '{':
				kind = "an object"
			case 't':
				kind = "true"
			}
			return fmt.Errorf("env %s must be a string, a number, or null or false to remove it, got %s", name, kind)
		case !value.Unset && strings.ContainsRune(value.Value, 0):
			return fmt.Errorf("environment variable %q contains NUL", name)
		}
	}
	return nil
}

func (v EnvVars) removed() []string {
	var names []string
	for name, value := range v {
		if value.Unset {
			names = append(names, name)
		}
	}
	slices.Sort(names)
	return names
}

func (v EnvVars) Apply(base []string) ([]string, error) {
	if err := v.validate(); err != nil {
		return nil, err
	}
	if len(v) == 0 {
		return base, nil
	}
	env := make([]string, 0, len(base)+len(v))
	env = append(env, base...)
	equal := envNameEqual(runtime.GOOS == "windows")
	env = keepRemoved(env, v.removed(), equal)
	for _, name := range slices.Sorted(maps.Keys(v)) {
		if value := v[name]; !value.Unset {
			env = setEnvWithMatch(env, name, value, equal)
		}
	}
	return env, nil
}

func envNameEqual(fold bool) func(string, string) bool {
	if fold {
		return strings.EqualFold
	}
	return func(a, b string) bool { return a == b }
}

func keepRemoved(env, names []string, equal func(string, string) bool) []string {
	return slices.DeleteFunc(env, func(entry string) bool {
		key, _, _ := strings.Cut(entry, "=")
		return slices.ContainsFunc(names, func(name string) bool { return equal(key, name) })
	})
}

func setEnv(env []string, name string, value EnvValue) []string {
	return setEnvWithMatch(env, name, value, envNameEqual(runtime.GOOS == "windows"))
}

func setEnvWithMatch(env []string, name string, value EnvValue, equal func(string, string) bool) []string {
	env = slices.DeleteFunc(env, func(entry string) bool {
		key, _, _ := strings.Cut(entry, "=")
		return equal(key, name)
	})
	if !value.Unset {
		env = append(env, name+"="+value.Value)
	}
	return env
}
