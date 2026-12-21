package http

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/rvabraham/spot/server/internal/script/lualib"

	"github.com/rvabraham/spot/server/internal/session"
)

type clientActionArgs struct {
	blockTarget
	Name    string          `json:"action"`
	Args    json.RawMessage `json:"args"`
	Origin  string          `json:"origin"`
	Server  string          `json:"server"`
	Servers []struct {
		Name string `json:"name"`
		ID   string `json:"id"`
	} `json:"servers"`
}

func actionAttached(ctx context.Context, sess *session.Session) bool {
	scope, _ := ctx.Value(connectionKey{}).(*connectionScope)
	return scope != nil && (scope.eventScope != "" || scope.attached[sess.ID()] == sess)
}

// ? Only block dispatch is supported; the fixture has no configured action runtime.
func (s *SessionControl) clientAction(reg *Registry) func(context.Context, clientActionArgs) (any, error) {
	return func(ctx context.Context, req clientActionArgs) (any, error) {
		if req.Name == "" || req.Origin == "script" || req.SessionID.IsZero() && !req.BlockID.IsZero() {
			return nil, errors.New("bad_request: invalid action, origin or target")
		}
		req.Args = bytes.TrimSpace(req.Args)
		if bytes.Equal(req.Args, []byte("null")) {
			req.Args = nil
		}
		if len(req.Args) > 0 && req.Args[0] != '{' {
			return nil, errors.New("bad_request: args must be an object")
		}
		servers := make(map[string]bool)
		for _, server := range req.Servers {
			if server.Name == "" || server.ID == "" || servers[server.Name] {
				return nil, errors.New("bad_request: invalid servers")
			}
			servers[server.Name] = true
		}
		if req.Server != "" && (!servers[req.Server] || strings.Contains(req.Name, ".")) {
			return nil, errors.New("bad_request: invalid server for action")
		}
		var sess *session.Session
		if !req.SessionID.IsZero() && req.Server == "" {
			var err error
			sess, err = s.lookup(req.SessionID)
			if err != nil {
				return nil, err
			}
			if !actionAttached(ctx, sess) {
				return nil, errors.New("conflict: client is not attached")
			}
		}
		name := req.Name
		creator, ok := reg.creators[name]
		if !ok {
			return nil, errors.New("not_found: unknown action")
		}
		if sess == nil {
			return nil, errors.New("bad_request: session_id is required")
		}
		method := strings.TrimPrefix(name, creator+".")
		var actions []struct {
			Name string          `json:"name"`
			Args json.RawMessage `json:"args"`
		}
		if raw := reg.methods[name].Actions; len(raw) > 0 {
			if err := json.Unmarshal(raw, &actions); err != nil {
				return nil, err
			}
		}
		for _, action := range actions {
			if action.Name == method {
				if len(req.Args) > 0 {
					return nil, errors.New("bad_request: block action does not take args")
				}
				req.Args = action.Args
				break
			}
		}
		if req.BlockID.IsZero() {
			req.BlockID = sess.FocusedPlace().BlockID
		}
		if req.BlockID.IsZero() {
			return nil, errors.New("conflict: no focused block")
		}
		block, ok := sess.Block(req.BlockID)
		if !ok {
			return nil, errors.New("not_found: block")
		}
		if block.CreatorName() != creator {
			return nil, errors.New("conflict: block creator does not match action")
		}
		out, err := callBlockMethod(ctx, sess, req.BlockID, creator, method, req.Args)
		if err != nil {
			return nil, err
		}
		return struct {
			Result        any   `json:"result,omitempty"`
			ClientActions []any `json:"client_actions"`
		}{out, []any{}}, nil
	}
}

func clientKey(ctx context.Context, sess *session.Session, req struct {
	blockTarget
	Key    json.RawMessage `json:"key"`
	Prefix []string        `json:"prefix"`
}) (any, error) {
	if !actionAttached(ctx, sess) {
		return nil, errors.New("conflict: client is not attached")
	}
	parsed, err := decodeMethod(func(_ context.Context, k keyInput) (any, error) {
		if k.Consumed == nil {
			k.Consumed = new(string)
		}
		if k.Text == nil {
			k.Text = new(string)
		}
		if k.Composing == nil {
			k.Composing = new(bool)
		}
		if k.Codepoint == nil {
			k.Codepoint = new(int32)
		}
		return k, validateKey(k)
	})(ctx, req.Key)
	if err != nil {
		return nil, err
	}
	key := parsed.(keyInput)
	for _, key := range req.Prefix {
		if key == "" || strings.TrimSpace(key) != key || strings.Contains(key, ">") {
			return nil, errors.New("bad_request: invalid key in prefix: " + key)
		}
	}
	reply := struct {
		Handled bool `json:"handled"`
	}{}
	if req.BlockID.IsZero() {
		req.BlockID = sess.FocusedPlace().BlockID
	}
	scope := ctx.Value(connectionKey{}).(*connectionScope)
	if *key.Action != "release" {
		name := strings.TrimPrefix(*key.Key, "key_")
		if *key.Mods != "" {
			name = *key.Mods + "+" + name
		}
		sequence := strings.Join(append(req.Prefix, name), ">")
		call, cancel := context.WithTimeout(ctx, 5*time.Second)
		defer cancel()
		runtimes := []*lualib.Runtime{scope.script}
		if scope.config != nil {
			runtimes = append(runtimes, &scope.config.runtime)
		}
		for _, runtime := range runtimes {
			if runtime == nil {
				continue
			}
			reply.Handled, err = runtime.DispatchFunction(call, sequence)
			if err != nil || reply.Handled {
				return reply, err
			}
		}
	}
	if req.BlockID.IsZero() {
		return reply, nil
	}
	return reply, sess.SendBlockInput(ctx, req.BlockID, "key", req.Key)
}
