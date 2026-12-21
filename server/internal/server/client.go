package server

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/rvabraham/spot/server/internal/script/lualib"
)

type setClientScriptOutput struct {
	Bindings    []string           `json:"bindings"`
	Diagnostics []ConfigDiagnostic `json:"diagnostics"`
}

func decodeClientSetScriptInput(raw json.RawMessage) ([]lualib.Script, error) {
	var in struct {
		Scripts json.RawMessage `json:"scripts"`
	}
	if err := decodeAPIObject(raw, &in); err != nil {
		return nil, err
	}
	if in.Scripts == nil {
		return nil, actionErrorf("bad_request", "scripts is required")
	}
	var elements []json.RawMessage
	if err := json.Unmarshal(in.Scripts, &elements); err != nil {
		return nil, actionErrorf("bad_request", "%v", err)
	}
	scripts := make([]lualib.Script, 0, len(elements))
	for i, element := range elements {
		var item struct {
			Name   string  `json:"name"`
			Source *string `json:"source"`
		}
		if err := decodeAPIObject(element, &item); err != nil {
			return nil, err
		}
		if item.Source == nil {
			return nil, actionErrorf("bad_request", "script source is required")
		}
		if item.Name == "" {
			item.Name = fmt.Sprintf("script-%d.lua", i+1)
		}
		scripts = append(scripts, lualib.Script{Name: item.Name, Source: *item.Source})
	}
	return scripts, nil
}

func (s *Stream) serveClientSetScript(ctx context.Context, raw json.RawMessage) (setClientScriptOutput, error) {
	scripts, err := decodeClientSetScriptInput(raw)
	if err != nil {
		return setClientScriptOutput{}, err
	}
	return s.setClientScript(ctx, scripts)
}

// ? The clean Lua runtime implements bindings, not the native spot action API.
func (s *Stream) setClientScript(ctx context.Context, scripts []lualib.Script) (setClientScriptOutput, error) {
	s.scriptMu.Lock()
	defer s.scriptMu.Unlock()
	if !s.available() {
		return setClientScriptOutput{}, actionErrorf("client_unavailable", "stream is unavailable")
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	stop := context.AfterFunc(s.ctx, cancel)
	defer stop()
	out := setClientScriptOutput{Bindings: []string{}, Diagnostics: []ConfigDiagnostic{}}
	if len(scripts) == 0 {
		s.script.Close()
		return out, nil
	}
	if err := s.script.ReloadScripts(ctx, scripts); err != nil {
		return setClientScriptOutput{}, actionErrorf("bad_request", "%v", err)
	}
	for _, key := range s.script.FunctionKeys() {
		if !strings.Contains(key, ">") {
			out.Bindings = append(out.Bindings, key)
		}
	}
	return out, nil
}
