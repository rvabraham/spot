package http

import (
	"context"
	_ "embed"
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"strings"

	"github.com/rvabraham/spot/server/internal/netapi"
	"github.com/rvabraham/spot/server/internal/server"
	"github.com/rvabraham/spot/server/internal/session"
	"github.com/rvabraham/spot/server/internal/sessionapi"
)

type Descriptor = sessionapi.Descriptor

type Registry struct {
	methods   map[string]Descriptor
	creators  map[string]string
	schema    []byte
	discovery json.RawMessage
	blocks    []blockCatalog
}

type blockCatalog = sessionapi.BlockCatalog

func NewRegistry() (*Registry, error) { return parseRegistry(server.WireHelpSchema()) }

//go:embed preview-audio.json
var previewAudioCatalog json.RawMessage

//go:embed preview-methods.json
var previewMethods json.RawMessage

func newPreviewRegistry() (*Registry, error) {
	var document map[string]json.RawMessage
	if err := json.Unmarshal(server.WireHelpSchema(), &document); err != nil {
		return nil, err
	}
	var blocks []map[string]json.RawMessage
	if err := json.Unmarshal(document["block_types"], &blocks); err != nil {
		return nil, err
	}
	var delta struct {
		Methods []json.RawMessage            `json:"methods"`
		Blocks  map[string][]json.RawMessage `json:"block_types"`
	}
	if err := json.Unmarshal(previewMethods, &delta); err != nil {
		return nil, err
	}
	var top []json.RawMessage
	if err := json.Unmarshal(document["methods"], &top); err != nil {
		return nil, err
	}
	var err error
	document["methods"], err = json.Marshal(append(top, delta.Methods...))
	if err != nil {
		return nil, err
	}
	delta.Blocks["com.superlogical.terminal"] = append(delta.Blocks["com.superlogical.terminal"], json.RawMessage(previewTerminalInputSchema))
	for _, block := range blocks {
		extra := delta.Blocks[strings.Trim(string(block["creator"]), `"`)]
		if len(extra) == 0 {
			continue
		}
		var methods []json.RawMessage
		if err := json.Unmarshal(block["methods"], &methods); err != nil {
			return nil, err
		}
		var err error
		block["methods"], err = json.Marshal(append(methods, extra...))
		if err != nil {
			return nil, err
		}
	}
	var audio map[string]json.RawMessage
	if err := json.Unmarshal(previewAudioCatalog, &audio); err != nil {
		return nil, err
	}
	document["block_types"], err = json.Marshal(append(blocks, audio))
	if err != nil {
		return nil, err
	}
	raw, err := json.Marshal(document)
	if err != nil {
		return nil, err
	}
	return parseRegistry(raw)
}

const previewTerminalInput = "com.superlogical.terminal.input"
const previewTerminalInputSince = 35
const previewTerminalInputSchema = `{
  "name": "input",
  "description": "Send text, pastes, and key presses to a terminal in one write.",
  "invoke": {"method": "com.superlogical.terminal.input"},
  "args_schema": {
    "type": "object",
    "properties": {
      "parts": {
        "type": ["null", "array"],
        "items": {
          "type": "object",
          "properties": {
            "text": {"type": ["null", "string"]},
            "paste": {"type": ["null", "string"]},
            "key": {"type": ["null", "string"]}
          },
          "additionalProperties": false
        }
      }
    },
    "required": ["parts"],
    "additionalProperties": false
  },
  "output_schema": {
    "type": "object",
    "properties": {"bytes_written": {"type": "integer"}},
    "required": ["bytes_written"],
    "additionalProperties": false
  }
}`

func parseRegistry(raw []byte) (*Registry, error) {
	var catalog struct {
		Methods []Descriptor   `json:"methods"`
		Blocks  []blockCatalog `json:"block_types"`
	}
	var document map[string]json.RawMessage
	if err := json.Unmarshal(raw, &document); err != nil {
		return nil, err
	}
	delete(document, "http")
	discovery, err := json.Marshal(document)
	if err != nil {
		return nil, err
	}
	if err := json.Unmarshal(raw, &catalog); err != nil {
		return nil, err
	}
	registry := &Registry{methods: make(map[string]Descriptor), creators: make(map[string]string), schema: raw, discovery: discovery, blocks: catalog.Blocks}
	entries := catalog.Methods
	for _, block := range catalog.Blocks {
		entries = append(entries, block.Methods...)
		for _, method := range block.Methods {
			registry.creators[method.Invoke.Method] = block.Creator
		}
	}
	for _, entry := range entries {
		name := entry.Invoke.Method
		if name == "" {
			return nil, fmt.Errorf("missing invoke method for %q", entry.Name)
		}
		if _, exists := registry.methods[name]; exists {
			return nil, fmt.Errorf("duplicate method %q", name)
		}
		registry.methods[name] = entry
	}
	return registry, nil
}

func (r *Registry) sessionHelp(_ context.Context, sess *session.Session, _ sessionTarget) (any, error) {
	return sessionapi.DescribeHelp(r.schema, sess.CreatorNames())
}

func (r *Registry) Lookup(name string) (Descriptor, bool) {
	entry, ok := r.methods[name]
	entry.Input = append(json.RawMessage(nil), entry.Input...)
	entry.Args = append(json.RawMessage(nil), entry.Args...)
	entry.Output = append(json.RawMessage(nil), entry.Output...)
	entry.Actions = append(json.RawMessage(nil), entry.Actions...)
	entry.ValidationNotes = slices.Clone(entry.ValidationNotes)
	return entry, ok
}

func (r *Registry) Len() int { return len(r.methods) }

func (r *Registry) serveHelp(w http.ResponseWriter) {
	writeJSON(w, http.StatusOK, r.schema)
}

func (h Control) dispatch(ctx context.Context, request ControlMessage, revision int, stream *server.Stream) (any, error) {
	if h.APIRevision == PreviewRevision {
		if since := previewMethodRevisions[request.Method]; since != 0 && revision < since {
			return nil, previewRevisionError(request.Method, since, revision, h.APIRevision)
		}
	}
	if stream != nil {
		next := func(ctx context.Context, payload json.RawMessage) (any, error) {
			return stream.APIHandler().ServeAPI(ctx, server.Request{Method: request.Method, Payload: payload})
		}
		return (revisionHandler{request.Method, revision, h.RevisionChanges[request.Method], next}).ServeAPI(ctx, request.Payload)
	}
	if method := h.Methods[request.Method]; method != nil {
		if h.Registry != nil && h.Registry.methods[request.Method].Local && !isLocalControl(ctx) {
			return nil, fmt.Errorf("forbidden: method requires a local socket")
		}
		return (revisionHandler{request.Method, revision, h.RevisionChanges[request.Method], method}).ServeAPI(ctx, request.Payload)
	}
	if h.Registry != nil {
		if request.Method == "help.all" {
			return h.Registry.discovery, nil
		}
		if _, ok := h.Registry.methods[request.Method]; ok {
			return nil, fmt.Errorf("method not implemented: %s", request.Method)
		}
	}
	return nil, &netapi.MethodNotFoundError{Method: request.Method}
}

func isWebSocketUpgrade(r *http.Request) bool {
	return strings.EqualFold(r.Header.Get("Upgrade"), "websocket")
}
