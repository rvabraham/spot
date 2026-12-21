package server

import (
	"encoding/json"
	"slices"
	"strings"
)

type clientActionDescription struct {
	Name        string          `json:"name"`
	Kind        string          `json:"kind,omitempty"`
	Title       string          `json:"title,omitempty"`
	Description string          `json:"description,omitempty"`
	Category    string          `json:"category,omitempty"`
	Keywords    string          `json:"keywords,omitempty"`
	Args        json.RawMessage `json:"args,omitempty"`
	Repeats     bool            `json:"repeats,omitempty"`
	Source      string          `json:"source,omitempty"`
}

type keyBinding struct {
	Keys   []string        `json:"keys"`
	Action string          `json:"action"`
	Args   json.RawMessage `json:"args,omitempty"`
	Source string          `json:"source,omitempty"`
	Mode   string          `json:"mode,omitempty"`
}

type keyRemoval struct {
	Keys   []string `json:"keys"`
	Action string   `json:"action,omitempty"`
	Mode   string   `json:"mode,omitempty"`
}

type keymapLayer struct {
	Name     string       `json:"name"`
	Bindings []keyBinding `json:"bindings"`
	Removals []keyRemoval `json:"removals"`
}

type clientKeymapInput struct {
	Actions       []clientActionDescription `json:"actions"`
	ServerActions string                    `json:"server_actions"`
	Defaults      []keymapLayer             `json:"defaults"`
	Overrides     []keymapLayer             `json:"overrides"`
}

type clientKeymapOutput struct {
	Bindings    []keyBinding               `json:"bindings"`
	Actions     *[]clientActionDescription `json:"actions,omitempty"`
	Diagnostics []ConfigDiagnostic         `json:"diagnostics"`
	Config      ConfigStatus               `json:"config"`
}

func invalidClientKeymapRequest(format string, args ...any) error {
	return actionErrorf("bad_request", format, args...)
}

func decodeClientKeymapInput(raw json.RawMessage) (clientKeymapInput, error) {
	var in clientKeymapInput
	if err := decodeAPIObject(raw, &in); err != nil {
		return in, err
	}
	names := make(map[string]bool)
	for _, group := range [][]keymapLayer{in.Defaults, in.Overrides} {
		for _, layer := range group {
			if layer.Name == "" || strings.Contains(layer.Name, ":") || names[layer.Name] {
				return in, invalidClientKeymapRequest("invalid or duplicate keymap layer name")
			}
			names[layer.Name] = true
			for _, binding := range layer.Bindings {
				if binding.Action == "" || len(binding.Keys) == 0 {
					return in, invalidClientKeymapRequest("invalid keymap binding")
				}
			}
			for _, removal := range layer.Removals {
				if len(removal.Keys) == 0 && (removal.Mode == "" || removal.Action != "") {
					return in, invalidClientKeymapRequest("invalid keymap removal")
				}
			}
		}
	}
	for _, action := range in.Actions {
		if action.Name == "" {
			return in, invalidClientKeymapRequest("client action name is required")
		}
	}
	return in, nil
}

func (s *Stream) recordActions(actions []clientActionDescription) {
	next := make(map[string]clientActionDescription, len(actions))
	for _, action := range actions {
		next[action.Name] = action
	}
	s.mu.Lock()
	s.actions = next
	s.mu.Unlock()
}

func (s *Stream) serveClientKeymap(raw json.RawMessage) (clientKeymapOutput, error) {
	in, err := decodeClientKeymapInput(raw)
	if err != nil {
		return clientKeymapOutput{}, err
	}
	s.recordActions(in.Actions)
	return s.clientKeymap(in), nil
}

// ? Layer merging preserves fixture key spellings, without the native mode or diagnostic resolver.
func (s *Stream) clientKeymap(in clientKeymapInput) clientKeymapOutput {
	out := clientKeymapOutput{Bindings: []keyBinding{}, Diagnostics: []ConfigDiagnostic{}, Config: s.server.configStatus()}
	layers := slices.Clone(in.Defaults)
	if config := s.server.config; config != nil {
		layers = append(layers, scriptLayer("config", config.runtime.FunctionKeys()))
	}
	layers = append(layers, scriptLayer("script", s.script.FunctionKeys()))
	layers = append(layers, in.Overrides...)
	for _, layer := range layers {
		for _, removal := range layer.Removals {
			out.Bindings = slices.DeleteFunc(out.Bindings, func(b keyBinding) bool {
				return b.Mode == removal.Mode && (len(removal.Keys) == 0 || slices.Equal(b.Keys, removal.Keys)) && (removal.Action == "" || removal.Action == b.Action)
			})
		}
		for _, binding := range layer.Bindings {
			binding.Source = layer.Name
			out.Bindings = append(out.Bindings, binding)
		}
	}
	slices.Reverse(out.Bindings)
	if in.ServerActions != "none" {
		actions := s.server.serverActions(in.ServerActions)
		out.Actions = &actions
	}
	return out
}

func scriptLayer(name string, keys []string) keymapLayer {
	layer := keymapLayer{Name: name}
	for _, key := range keys {
		layer.Bindings = append(layer.Bindings, keyBinding{Keys: strings.Split(key, ">"), Action: "client.key.forward"})
	}
	return layer
}
