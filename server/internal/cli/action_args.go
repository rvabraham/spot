package cli

import (
	"bytes"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
)

type argSchema struct {
	types []string
	enum  []json.RawMessage
}

func parseActionArgs(schema json.RawMessage, pairs []string) (json.RawMessage, error) {
	if len(pairs) == 0 {
		return nil, nil
	}
	properties, err := schemaProperties(schema)
	if err != nil {
		return nil, err
	}
	params := make(map[string]json.RawMessage, len(pairs))
	for _, pair := range pairs {
		name, value, ok := strings.Cut(pair, "=")
		if !ok || name == "" {
			return nil, fmt.Errorf("expected KEY=VALUE: %q", pair)
		}
		if _, exists := params[name]; exists {
			return nil, fmt.Errorf("duplicate action argument %q", name)
		}
		if properties == nil {
			params[name] = parseUntyped(value)
			continue
		}
		parameter, found := properties[name]
		if !found {
			return nil, fmt.Errorf("unknown action argument %q", name)
		}
		params[name], err = parameter.parse(value)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", name, err)
		}
	}
	return json.Marshal(params)
}

func schemaProperties(raw json.RawMessage) (map[string]argSchema, error) {
	if len(raw) == 0 {
		return nil, nil
	}
	var doc struct {
		Properties map[string]struct {
			Type json.RawMessage   `json:"type"`
			Enum []json.RawMessage `json:"enum"`
		} `json:"properties"`
	}
	if err := json.Unmarshal(raw, &doc); err != nil {
		return nil, err
	}
	if doc.Properties == nil {
		return nil, nil
	}
	properties := make(map[string]argSchema, len(doc.Properties))
	for key, property := range doc.Properties {
		schema := argSchema{enum: property.Enum}
		if len(property.Type) != 0 {
			var name string
			if err := json.Unmarshal(property.Type, &name); err == nil {
				if name != "" {
					schema.types = []string{name}
				}
			} else if err := json.Unmarshal(property.Type, &schema.types); err != nil {
				return nil, fmt.Errorf("argument %s type: %w", key, err)
			}
		}
		properties[key] = schema
	}
	return properties, nil
}

// ? Enum matching compares compact JSON literals rather than resolved schema values.
func (schema argSchema) parse(value string) (json.RawMessage, error) {
	if len(schema.types) == 0 && len(schema.enum) == 0 {
		return parseUntyped(value), nil
	}
	preference := []string{"null", "integer", "number", "boolean", "object", "array", "string"}
	for _, kind := range preference {
		if len(schema.types) != 0 && !slices.Contains(schema.types, kind) {
			continue
		}
		candidate, err := parseAs(kind, value)
		if err != nil {
			continue
		}
		if len(schema.enum) == 0 {
			return candidate, nil
		}
		for _, entry := range schema.enum {
			var normalized bytes.Buffer
			if json.Compact(&normalized, entry) == nil && bytes.Equal(normalized.Bytes(), candidate) {
				return candidate, nil
			}
		}
	}
	return nil, fmt.Errorf("value %q does not match the argument type or enum", value)
}

func parseAs(kind, value string) (json.RawMessage, error) {
	s := strings.TrimSpace(value)
	switch kind {
	case "string":
		return json.Marshal(value)
	case "null":
		if s == "null" {
			return json.RawMessage(s), nil
		}
	case "boolean":
		if b := strings.ToLower(s); b == "true" || b == "false" {
			return json.RawMessage(b), nil
		}
	case "integer":
		if isJSONNumber(s) && !strings.ContainsAny(s, ".eE") {
			return json.RawMessage(s), nil
		}
	case "number":
		if isJSONNumber(s) {
			return json.RawMessage(s), nil
		}
	case "array", "object":
		if s != "" && ((kind == "object" && s[0] == '{') || (kind == "array" && s[0] == '[')) {
			var compact bytes.Buffer
			if json.Compact(&compact, []byte(s)) == nil {
				return compact.Bytes(), nil
			}
		}
	}
	return nil, fmt.Errorf("expected %s, got %q", kind, value)
}

func parseUntyped(value string) json.RawMessage {
	switch value {
	case "true", "false", "null":
		return json.RawMessage(value)
	}
	if isJSONNumber(value) {
		return json.RawMessage(strings.TrimSpace(value))
	}
	for _, kind := range []string{"object", "array"} {
		if raw, err := parseAs(kind, value); err == nil {
			return raw
		}
	}
	raw, _ := json.Marshal(value)
	return raw
}

func isJSONNumber(value string) bool {
	s := strings.TrimSpace(value)
	return s != "" && (s[0] == '-' || s[0] >= '0' && s[0] <= '9') && json.Valid([]byte(s))
}
