package http

import (
	"context"
	"encoding/json"
	"errors"
	"regexp"
	"slices"
	"strings"

	"github.com/rvabraham/spot/server/internal/session"
)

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

type declaredAction struct {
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

type keymapMode struct {
	Name      string     `json:"name"`
	Exclusive bool       `json:"exclusive"`
	Blocked   [][]string `json:"blocked,omitempty"`
}

var validMode = regexp.MustCompile(`^[a-z0-9_-]+$`)

func modeSupported(mode string) bool {
	return mode == "" || mode != "root" && validMode.MatchString(mode)
}

// ? The fixture preserves key spellings without native parsing or diagnostics.
type keymapRequest struct {
	Actions       []declaredAction `json:"actions"`
	ServerActions string           `json:"server_actions"`
	Defaults      []keymapLayer    `json:"defaults"`
	Overrides     []keymapLayer    `json:"overrides"`
}

func (s *SessionControl) keymap(registry *Registry) func(context.Context, keymapRequest) (any, error) {
	return func(ctx context.Context, req keymapRequest) (any, error) {
		scope, _ := ctx.Value(connectionKey{}).(*connectionScope)
		if scope == nil {
			return nil, errors.New("control connection required")
		}
		bindings := []keyBinding{}
		seen := map[string]bool{}
		blocked := map[string][][]string{}
		for _, clientLayers := range [][]keymapLayer{req.Defaults, req.Overrides} {
			for _, layer := range clientLayers {
				if layer.Name == "" || strings.Contains(layer.Name, ":") || seen[layer.Name] {
					return nil, errors.New("bad_request: invalid or duplicate keymap layer name")
				}
				seen[layer.Name] = true
			}
		}
		layers := slices.Clone(req.Defaults)
		configLayer, config := s.config.keymap(s.fixture.instance, s.apiRevision == PreviewRevision)
		if len(configLayer.Bindings) != 0 {
			layers = append(layers, configLayer)
		}
		if scope.script != nil {
			script := functionLayer("script", scope.script)
			if len(script.Bindings) > 0 {
				layers = append(layers, script)
			}
		}
		layers = append(layers, req.Overrides...)
		for _, layer := range layers {
			for _, remove := range layer.Removals {
				if !modeSupported(remove.Mode) || len(remove.Keys) == 0 && (remove.Mode == "" || remove.Action != "") {
					return nil, errors.New("bad_request: invalid keymap removal")
				}
				bindings = slices.DeleteFunc(bindings, func(b keyBinding) bool {
					return b.Mode == remove.Mode && (len(remove.Keys) == 0 || slices.Equal(b.Keys, remove.Keys)) && (remove.Action == "" || remove.Action == b.Action)
				})
				if remove.Mode != "" && remove.Action == "" {
					if len(remove.Keys) == 0 {
						delete(blocked, remove.Mode)
					} else if !slices.ContainsFunc(blocked[remove.Mode], func(k []string) bool { return slices.Equal(k, remove.Keys) }) {
						blocked[remove.Mode] = append(blocked[remove.Mode], remove.Keys)
					}
				}
			}
			for _, bind := range layer.Bindings {
				if !modeSupported(bind.Mode) || bind.Action == "" || len(bind.Keys) == 0 {
					return nil, errors.New("bad_request: invalid keymap binding")
				}
				bind.Source = layer.Name
				bindings = append(bindings, bind)
			}
		}
		slices.Reverse(bindings)
		for _, bind := range bindings {
			if bind.Mode != "" {
				if _, ok := blocked[bind.Mode]; !ok {
					blocked[bind.Mode] = nil
				}
			}
		}
		modes := make([]keymapMode, 0, len(blocked))
		for name, keys := range blocked {
			modes = append(modes, keymapMode{Name: name, Blocked: keys})
		}
		slices.SortFunc(modes, func(a, b keymapMode) int { return strings.Compare(a.Name, b.Name) })
		for _, action := range req.Actions {
			if action.Name == "" {
				return nil, errors.New("bad_request: client action name is required")
			}
		}
		s.fixture.mu.Lock()
		for _, client := range s.fixture.clients {
			if client.ID == scope.id {
				client.actions = req.Actions
				break
			}
		}
		s.fixture.mu.Unlock()
		result := map[string]any{
			"bindings":    bindings,
			"diagnostics": []any{},
			"config":      config,
		}
		if len(modes) > 0 {
			result["modes"] = modes
		}
		if req.ServerActions != "none" && req.ServerActions != "configured" {
			actions, err := s.blockActions(registry)
			if err != nil {
				return nil, err
			}
			result["actions"] = actions
		}
		return result, nil
	}
}

func (s *SessionControl) blockActions(registry *Registry) ([]declaredAction, error) {
	probe, err := session.New(s.options...)
	if err != nil {
		return nil, err
	}
	defer probe.Close()
	names := probe.CreatorNames()
	actions := []declaredAction{}
	for _, block := range registry.blocks {
		if !slices.Contains(names, block.Creator) {
			continue
		}
		for _, method := range block.Methods {
			var declared []declaredAction
			if len(method.Actions) > 0 {
				if err := json.Unmarshal(method.Actions, &declared); err != nil {
					return nil, err
				}
			}
			if len(declared) == 0 {
				actions = append(actions, declaredAction{Name: method.Invoke.Method, Kind: "block", Description: method.Description, Args: method.Args})
			}
			for _, action := range declared {
				action.Name = block.Creator + "." + action.Name
				action.Kind = "block"
				action.Args = nil
				actions = append(actions, action)
			}
		}
	}
	slices.SortFunc(actions, func(a, b declaredAction) int { return strings.Compare(a.Name, b.Name) })
	return actions, nil
}
