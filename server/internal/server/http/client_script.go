package http

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/rvabraham/spot/server/internal/script/lualib"
)

// ? The fixture exposes only the lualib bind/unbind subset.
func setClientScript(ctx context.Context, args struct {
	Scripts json.RawMessage `json:"scripts"`
}) (any, error) {
	scope, _ := ctx.Value(connectionKey{}).(*connectionScope)
	if scope == nil {
		return nil, errors.New("control connection required")
	}
	if len(args.Scripts) == 0 {
		return nil, errors.New("bad_request: scripts is required")
	}
	var input []struct {
		Name   string  `json:"name"`
		Source *string `json:"source"`
	}
	decoder := json.NewDecoder(bytes.NewReader(args.Scripts))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&input); err != nil {
		return nil, fmt.Errorf("bad_request: %w", err)
	}
	scripts := make([]lualib.Script, 0, len(input))
	for i, script := range input {
		if script.Source == nil {
			return nil, errors.New("bad_request: script source is required")
		}
		name := script.Name
		if name == "" {
			name = fmt.Sprintf("script-%d.lua", i+1)
		}
		scripts = append(scripts, lualib.Script{Name: name, Source: *script.Source})
	}
	load, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	if scope.script == nil {
		scope.script = lualib.New(nil)
	}
	if err := scope.script.ReloadScripts(load, scripts); err != nil {
		return nil, fmt.Errorf("bad_request: %w", err)
	}
	if scope.apiRevision >= PreviewRevision && len(scripts) == 0 {
		return struct{}{}, nil
	}
	bindings := []string{}
	for _, key := range scope.script.FunctionKeys() {
		if !strings.Contains(key, ">") {
			bindings = append(bindings, key)
		}
	}
	return map[string]any{"bindings": bindings, "diagnostics": []any{}}, nil
}
