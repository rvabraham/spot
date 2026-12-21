package server

import (
	"context"
	_ "embed"
	"encoding/json"
	"maps"
	"slices"
	"strings"

	"github.com/rvabraham/spot/server/internal/session"
)

//go:embed api-schema.json
var wireHelpSchema []byte

func WireHelpSchema() []byte { return slices.Clone(wireHelpSchema) }

type HelpInvoke struct {
	Method string `json:"method"`
}

type HelpMethod struct {
	Name            string          `json:"name"`
	Description     string          `json:"description"`
	Invoke          HelpInvoke      `json:"invoke"`
	Local           bool            `json:"local,omitempty"`
	InputSchema     json.RawMessage `json:"input_schema,omitempty"`
	OutputSchema    json.RawMessage `json:"output_schema,omitempty"`
	RequestExample  string          `json:"request_example,omitempty"`
	ResponseExample string          `json:"response_example,omitempty"`
	ValidationNotes []string        `json:"validation_notes,omitempty"`
}

type HelpBlockMethod struct {
	Name            string          `json:"name"`
	Description     string          `json:"description"`
	Invoke          HelpInvoke      `json:"invoke"`
	ArgsSchema      json.RawMessage `json:"args_schema,omitempty"`
	OutputSchema    json.RawMessage `json:"output_schema,omitempty"`
	Actions         json.RawMessage `json:"actions,omitempty"`
	ValidationNotes []string        `json:"validation_notes,omitempty"`
}

type HelpBlockType struct {
	Creator string            `json:"creator"`
	Flavors []string          `json:"flavors"`
	Methods []HelpBlockMethod `json:"methods"`
}

type HelpCatalog struct {
	Methods    []HelpMethod    `json:"methods"`
	BlockTypes []HelpBlockType `json:"block_types"`
}

func (s *Server) DescribeHelp() HelpCatalog {
	var wire HelpCatalog
	if err := json.Unmarshal(wireHelpSchema, &wire); err != nil {
		panic(err)
	}
	return HelpCatalog{Methods: s.describeMethods(wire.Methods), BlockTypes: s.describeBlockTypes(wire.BlockTypes)}
}

type helpAllHandler struct{ server *Server }

func (h *helpAllHandler) ServeAPI(_ context.Context, raw json.RawMessage) (any, error) {
	if err := decodeAPIObject(raw, &struct{}{}); err != nil {
		return nil, err
	}
	return h.server.DescribeHelp(), nil
}

func (h *helpAllHandler) MethodDesc() HelpMethod {
	var wire HelpCatalog
	if err := json.Unmarshal(wireHelpSchema, &wire); err != nil {
		panic(err)
	}
	return buildHelpMethod("help.all", h.server.router.methods["help.all"], helpMethodMetadata(wire.Methods))
}

// ? Schemas are sourced from the captured wire catalog, not reflected from handler types.
func (s *Server) describeMethods(wire []HelpMethod) []HelpMethod {
	metadata := helpMethodMetadata(wire)
	out := make([]HelpMethod, 0, len(s.router.methods))
	for _, route := range s.router.dispatch.MethodDesc() {
		name := route.Method
		method := s.router.methods[name]
		if method.describe != nil {
			out = append(out, method.describe())
		} else {
			out = append(out, buildHelpMethod(name, method, metadata))
		}
	}
	slices.SortFunc(out, func(a, b HelpMethod) int { return strings.Compare(a.Name, b.Name) })
	return out
}

func methodDescription(name string, local bool) HelpMethod {
	var wire HelpCatalog
	if err := json.Unmarshal(wireHelpSchema, &wire); err != nil {
		panic(err)
	}
	return buildHelpMethod(name, apiMethod{local: local}, helpMethodMetadata(wire.Methods))
}

func buildHelpMethod(name string, method apiMethod, metadata map[string]HelpMethod) HelpMethod {
	desc := metadata[name]
	if desc.Name == "" {
		desc.Name = name
	}
	desc.Invoke.Method = name
	desc.Local = method.local
	desc.InputSchema, desc.OutputSchema = helpMethodSchemas(desc)
	return desc
}

func helpMethodSchemas(desc HelpMethod) (json.RawMessage, json.RawMessage) {
	return slices.Clone(desc.InputSchema), slices.Clone(desc.OutputSchema)
}

func helpMethodMetadata(methods []HelpMethod) map[string]HelpMethod {
	out := make(map[string]HelpMethod, len(methods))
	for _, method := range methods {
		out[method.Invoke.Method] = method
	}
	return out
}

func (s *Server) describeBlockTypes(wire []HelpBlockType) []HelpBlockType {
	known := make(map[string]HelpBlockType, len(wire))
	for _, block := range wire {
		known[block.Creator] = block
	}
	out := make([]HelpBlockType, 0, len(s.creatorCache))
	for _, name := range slices.Sorted(maps.Keys(s.creatorCache)) {
		creator := s.creatorCache[name]
		block := known[name]
		block.Creator = name
		block.Flavors = []string{}
		for _, flavor := range slices.Sorted(maps.Keys(creator.Flavors())) {
			block.Flavors = append(block.Flavors, name+"."+flavor)
		}
		block.Methods = describeBlockMethods(name, creator.DescribeAPI(), block.Methods)
		out = append(out, block)
	}
	return out
}

func describeBlockMethods(creator string, api session.CreatorAPIDescriptor, wire []HelpBlockMethod) []HelpBlockMethod {
	known := make(map[string]HelpBlockMethod, len(wire))
	for _, method := range wire {
		known[method.Name] = method
	}
	if methods, ok := api["methods"]; ok {
		var listed session.CreatorAPIDescriptor
		if json.Unmarshal(methods, &listed) == nil {
			api = listed
		}
	}
	out := make([]HelpBlockMethod, 0, len(api))
	for _, name := range slices.Sorted(maps.Keys(api)) {
		desc := known[name]
		var entry struct {
			Description  string          `json:"description"`
			InputSchema  json.RawMessage `json:"input_schema"`
			OutputSchema json.RawMessage `json:"output_schema"`
			Actions      json.RawMessage `json:"actions"`
		}
		if err := json.Unmarshal(api[name], &entry); err != nil {
			continue
		}
		desc.Name = name
		desc.Invoke.Method = creator + "." + name
		if entry.Description != "" {
			desc.Description = entry.Description
		}
		if entry.InputSchema != nil {
			desc.ArgsSchema = entry.InputSchema
		}
		if entry.OutputSchema != nil {
			desc.OutputSchema = entry.OutputSchema
		}
		if entry.Actions != nil {
			desc.Actions = entry.Actions
		}
		out = append(out, desc)
	}
	return out
}

type blockAction struct {
	clientActionDescription
	creator string
	method  string
	args    json.RawMessage
	preset  bool
}

func (s *Server) serverActions(scope string) []clientActionDescription {
	out := []clientActionDescription{}
	if scope != "configured" {
		for _, action := range s.buildBlockActions() {
			out = append(out, action.clientActionDescription)
		}
	}
	return out
}

func (s *Server) buildBlockActions() []blockAction {
	var wire HelpCatalog
	if err := json.Unmarshal(wireHelpSchema, &wire); err != nil {
		panic(err)
	}
	var actions []blockAction
	for _, block := range s.describeBlockTypes(wire.BlockTypes) {
		actions = append(actions, blockTypeActions(block)...)
	}
	slices.SortFunc(actions, func(a, b blockAction) int { return strings.Compare(a.Name, b.Name) })
	return actions
}

// ? Action metadata is recovered from the fixture creator descriptor and wire catalog.
func blockTypeActions(block HelpBlockType) []blockAction {
	var out []blockAction
	for _, method := range block.Methods {
		var declared []clientActionDescription
		if len(method.Actions) > 0 && json.Unmarshal(method.Actions, &declared) != nil {
			continue
		}
		if len(declared) == 0 {
			out = append(out, blockAction{clientActionDescription: clientActionDescription{Name: method.Invoke.Method, Kind: "block", Description: method.Description, Args: method.ArgsSchema}, creator: block.Creator, method: method.Name})
		}
		for _, action := range declared {
			args := action.Args
			action.Name = block.Creator + "." + action.Name
			action.Kind = "block"
			action.Args = nil
			out = append(out, blockAction{clientActionDescription: action, creator: block.Creator, method: method.Name, args: args, preset: true})
		}
	}
	return out
}
