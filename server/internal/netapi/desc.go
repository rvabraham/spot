package netapi

import (
	"encoding/json"
	"reflect"
	"slices"
	"strings"

	"github.com/google/jsonschema-go/jsonschema"
)

type MethodDesc struct {
	Method         string
	Description    string
	Input, Output  *jsonschema.Schema
	Ordered, Local bool
}

type HandlerDesc interface {
	Handler
	MethodDesc() []MethodDesc
}

type describedHandler struct {
	Handler
	descs []MethodDesc
}

func DescribeHandler(h Handler, descs ...MethodDesc) HandlerDesc {
	return &describedHandler{h, slices.Clone(descs)}
}

func (h *describedHandler) MethodDesc() []MethodDesc { return slices.Clone(h.descs) }

func LocalHandler(h HandlerDesc) HandlerDesc {
	descs := h.MethodDesc()
	for i := range descs {
		descs[i].Local = true
	}
	return DescribeHandler(h, descs...)
}

func OrderedHandler(h HandlerDesc) HandlerDesc {
	descs := h.MethodDesc()
	for i := range descs {
		descs[i].Ordered = true
	}
	return DescribeHandler(h, descs...)
}

func (r *Router) MethodDesc() []MethodDesc {
	var descs []MethodDesc
	for _, handler := range r.patterns {
		if h, ok := handler.(HandlerDesc); ok {
			descs = append(descs, h.MethodDesc()...)
		}
	}
	slices.SortFunc(descs, func(a, b MethodDesc) int { return strings.Compare(a.Method, b.Method) })
	return descs
}

func MustSchema[T any](overrides ...SchemaOverride) *jsonschema.Schema {
	types := map[reflect.Type]*jsonschema.Schema{
		reflect.TypeFor[json.RawMessage](): {},
	}
	for _, override := range overrides {
		types[override.typ] = override.schema
	}
	schema, err := jsonschema.For[T](&jsonschema.ForOptions{TypeSchemas: types})
	if err != nil {
		panic(err)
	}
	return schema
}

type SchemaOverride struct {
	typ    reflect.Type
	schema *jsonschema.Schema
}

func SchemaFor[T any](schema *jsonschema.Schema) SchemaOverride {
	return SchemaOverride{reflect.TypeFor[T](), schema}
}
