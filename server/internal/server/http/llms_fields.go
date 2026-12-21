package http

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"
)

// ? Render the JSON Schema keywords present in the clean catalog; native reference anchors are not retained.
type llmsSchema map[string]any
type llmsFieldSet struct{}
type llmsFieldWriter struct{ strings.Builder }

func (*llmsFieldSet) render(raw json.RawMessage) string {
	var schema llmsSchema
	if json.Unmarshal(raw, &schema) != nil || len(schema) == 0 {
		return llmsNoFields()
	}
	var w llmsFieldWriter
	if llmsChildObject(schema) != nil {
		w.object(schema, "")
	} else {
		w.field("", schema, false, "")
	}
	return w.String()
}

func llmsNoFields() string { return "No documented fields.\n" }

func (w *llmsFieldWriter) object(schema llmsSchema, indent string) {
	fields := llmsChildObject(schema)
	required, _ := schema["required"].([]any)
	for _, name := range llmsPropertyNames(fields) {
		child, _ := fields[name].(map[string]any)
		w.field(name, child, slices.Contains(required, any(name)), indent)
	}
	if len(fields) == 0 {
		w.WriteString(indent + llmsNoFields())
	}
}

func (w *llmsFieldWriter) field(name string, schema llmsSchema, required bool, indent string) {
	fmt.Fprintf(w, "%s- ", indent)
	if name != "" {
		fmt.Fprintf(w, "%s: ", llmsObjectKey(name))
	}
	w.WriteString(llmsType(schema))
	if required {
		w.WriteString(" (required)")
	}
	if description := llmsDescription(schema); description != "" {
		fmt.Fprintf(w, " — %s", description)
	}
	if constraints := llmsConstraints(schema); constraints != "" {
		fmt.Fprintf(w, " (%s)", constraints)
	}
	w.WriteByte('\n')
	if llmsChildObject(schema) != nil {
		w.object(schema, indent+"  ")
	}
}

func llmsObjectKey(name string) string { return "`" + strings.ReplaceAll(name, "`", "\\`") + "`" }

func llmsPropertyNames(fields llmsSchema) []string {
	names := make([]string, 0, len(fields))
	for name := range fields {
		names = append(names, name)
	}
	slices.Sort(names)
	return names
}

func llmsChildObject(schema llmsSchema) llmsSchema {
	fields, _ := schema["properties"].(map[string]any)
	return fields
}

func llmsDescription(schema llmsSchema) string {
	value, _ := schema["description"].(string)
	return strings.Join(strings.Fields(value), " ")
}

func llmsType(schema llmsSchema) string {
	switch {
	case schemaEncodesAs(schema, "array"):
		return llmsArrayType(schema)
	case schemaEncodesAs(schema, "object") || llmsChildObject(schema) != nil:
		return llmsObjectType(schema)
	}
	if kind, ok := schema["type"].(string); ok {
		return kind
	}
	if kinds, ok := schema["type"].([]any); ok {
		labels := make([]string, 0, len(kinds))
		for _, k := range kinds {
			if label, ok := k.(string); ok {
				labels = append(labels, label)
			}
		}
		if len(labels) > 0 {
			return strings.Join(labels, " or ")
		}
	}
	if ref, ok := schema["$ref"].(string); ok {
		return ref
	}
	return "any"
}

func llmsArrayType(schema llmsSchema) string {
	items, _ := schema["items"].(map[string]any)
	return "array of " + llmsPlural(llmsType(items))
}

func llmsObjectType(schema llmsSchema) string {
	if values, ok := schema["additionalProperties"].(map[string]any); ok {
		return "object with " + llmsPlural(llmsType(values)) + " as values"
	}
	return "object"
}

func llmsPlural(kind string) string {
	switch kind {
	case "any":
		return "values"
	case "integer", "number", "object", "string", "boolean", "array":
		return kind + "s"
	default:
		return kind + " values"
	}
}

func llmsConstraints(schema llmsSchema) string {
	var out []string
	if values, ok := schema["enum"].([]any); ok {
		out = append(out, "one of "+llmsValueList(values))
	}
	for _, key := range []string{"const", "minimum", "maximum", "minLength", "maxLength", "minItems", "maxItems", "pattern", "format", "default"} {
		if v, ok := schema[key]; ok {
			out = append(out, key+" "+llmsValue(v))
		}
	}
	return strings.Join(out, ", ")
}

func llmsValueList(values []any) string {
	labels := make([]string, len(values))
	for i, v := range values {
		labels[i] = llmsValue(v)
	}
	return strings.Join(labels, ", ")
}

func llmsValue(value any) string {
	b, _ := json.Marshal(value)
	return string(b)
}

func schemaEncodesAs(schema llmsSchema, kind string) bool {
	switch v := schema["type"].(type) {
	case string:
		return v == kind
	case []any:
		return slices.Contains(v, any(kind))
	default:
		return false
	}
}
