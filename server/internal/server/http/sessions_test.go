package http

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"

	"github.com/rvabraham/spot/server/internal/session"
)

type testBlock struct{}

func TestTerminalControlC(t *testing.T) {
	for _, method := range []string{"block.event", "client.key"} {
		t.Run(method, func(t *testing.T) {
			store, h, err := NewSessionControl(func(*http.Request) bool { return true }, TerminalCreator())
			if err != nil {
				t.Fatal(err)
			}
			defer store.Close()
			srv := httptest.NewServer(h)
			defer srv.Close()
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			client, err := OpenControl(ctx, srv.URL+"/api/control", nil)
			if err != nil {
				t.Fatal(err)
			}
			defer client.Close()
			call := func(method string, args any, out any) {
				t.Helper()
				raw, err := json.Marshal(args)
				if err != nil {
					t.Fatal(err)
				}
				reply, err := client.Call(ctx, method, raw)
				if err != nil {
					t.Fatal(method, err)
				}
				if out != nil {
					if err := json.Unmarshal(reply, out); err != nil {
						t.Fatal(err)
					}
				}
			}
			var sid map[string]string
			call("session.create", map[string]any{}, &sid)
			call("session.attach", sid, nil)
			var window struct {
				Blocks []string `json:"block_ids"`
			}
			call("session.new_window", map[string]any{
				"session_id": sid["session_id"],
				"layout": map[string]any{"block": map[string]any{
					"flavor": "com.superlogical.terminal.shell",
					"options": map[string]any{"shell": "none", "command": []string{
						"/bin/sh", "-c", "trap 'exit 42' INT; printf ready; while :; do /bin/sleep 1; done",
					}},
				}},
			}, &window)
			if len(window.Blocks) != 1 {
				t.Fatal(window)
			}
			target := map[string]any{"session_id": sid["session_id"], "block_id": window.Blocks[0]}
			tick := time.NewTicker(10 * time.Millisecond)
			defer tick.Stop()
			wait := func(check func() bool) {
				t.Helper()
				for !check() {
					select {
					case <-tick.C:
					case <-ctx.Done():
						t.Fatal("terminal did not become ready or receive SIGINT")
					}
				}
			}
			format := map[string]any{"session_id": sid["session_id"], "block_id": window.Blocks[0], "args": map[string]string{"format": "text"}}
			wait(func() bool {
				var out struct{ Content string }
				call("com.superlogical.terminal.format", format, &out)
				return strings.Contains(out.Content, "ready")
			})
			payload := json.RawMessage(`{"key":"key_c","mods":"ctrl","consumed_mods":"","text":"","unshifted_codepoint":99,"composing":false,"action":"press"}`)
			if method == "block.event" {
				target["event"] = map[string]any{"type": "key", "payload": payload}
			} else {
				target["key"] = payload
			}
			call(method, target, nil)
			process := map[string]string{"session_id": sid["session_id"], "block_id": window.Blocks[0]}
			wait(func() bool {
				var out struct {
					LastExit *terminalExit `json:"last_exit"`
				}
				call("com.superlogical.terminal.process", process, &out)
				if out.LastExit == nil {
					return false
				}
				if out.LastExit.Code != 42 {
					t.Fatalf("SIGINT trap exit: %+v", out.LastExit)
				}
				return true
			})
		})
	}
}

func TestFixtureClientScript(t *testing.T) {
	store, h, err := NewSessionControl(func(*http.Request) bool { return true })
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	srv := httptest.NewServer(h)
	defer srv.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	client, err := OpenControl(ctx, srv.URL+"/api/control", nil)
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	call := func(method, payload string) string {
		t.Helper()
		data, err := client.Call(ctx, method, json.RawMessage(payload))
		if err != nil {
			t.Fatal(method, err)
		}
		return string(data)
	}
	create := call("session.create", `{}`)
	call("session.attach", create)
	for _, input := range []string{`{}`, `{"scripts":[{"source":"","extra":true}]}`, `{"scripts":[null]}`} {
		if _, err := client.Call(ctx, "client.set_script", json.RawMessage(input)); err == nil || !strings.Contains(err.Error(), "bad_request") {
			t.Fatalf("%s: %v", input, err)
		}
	}
	if got := call("client.set_script", `{"scripts":[{"source":"take = true"},{"source":"rex.bind('ctrl+g', function() return take end); rex.bind('ctrl+b>g', function() return take end)"}]}`); !strings.Contains(got, `"bindings":["ctrl+g"]`) {
		t.Fatal(got)
	}
	if got := call("client.keymap", `{"server_actions":"none"}`); !strings.Contains(got, "client.key.forward") || !strings.Contains(got, `"keys":["ctrl+b","g"]`) {
		t.Fatal(got)
	}
	if _, err := client.Call(ctx, "client.set_script", json.RawMessage(`{"scripts":[{"source":"not valid Lua"}]}`)); err == nil || !strings.Contains(err.Error(), "bad_request") {
		t.Fatal(err)
	}
	key := strings.TrimSuffix(create, "}") + `,"key":{"key":"key_g","mods":"ctrl","consumed_mods":"","text":"","unshifted_codepoint":103,"composing":false,"action":"press"}}`
	if got := call("client.key", key); got != `{"handled":true}` {
		t.Fatal(got)
	}
	sequence := strings.TrimSuffix(strings.Replace(key, `"mods":"ctrl"`, `"mods":""`, 1), "}") + `,"prefix":["ctrl+b"]}`
	if got := call("client.key", sequence); got != `{"handled":true}` {
		t.Fatal(got)
	}
	call("client.set_script", `{"scripts":null}`)
	if got := call("client.key", key); got != `{"handled":false}` {
		t.Fatal(got)
	}
}

func TestFixtureReverseFocus(t *testing.T) {
	store, h, err := NewSessionControl(func(*http.Request) bool { return true }, FilesystemCreator(t.TempDir()))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	srv := httptest.NewServer(h)
	defer srv.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	url := srv.URL + "/api/control"
	client, err := OpenControl(ctx, url, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	call := func(method string, args any, out any) {
		t.Helper()
		body, err := json.Marshal(args)
		if err != nil {
			t.Fatal(err)
		}
		data, err := client.Call(ctx, method, body)
		if err != nil {
			t.Fatal(method, err)
		}
		if out != nil {
			if err := json.Unmarshal(data, out); err != nil {
				t.Fatal(err)
			}
		}
	}
	var created sessionTarget
	spec := json.RawMessage(`{"layout":{"block":{"flavor":"com.superlogical.fs.fs"}}}`)
	call("session.create", map[string]any{"initial_windows": []json.RawMessage{spec, spec, spec}}, &created)
	var attachment attachmentResult
	call("session.attach", created, &attachment)
	windows := attachment.View.Windows
	if len(windows) != 3 {
		t.Fatalf("expected three windows, got %v", windows)
	}
	for i, w := range windows {
		if w.ID == attachment.View.Active {
			windows[0], windows[i] = windows[i], windows[0]
			break
		}
	}
	for _, w := range windows {
		call("session.focus_window", windowTarget{created, w.ID}, nil)
	}
	var result struct {
		Reversed bool   `json:"reversed"`
		Cursor   uint64 `json:"cursor"`
		WindowID string `json:"window_id"`
	}
	call("focus_history.reverse", map[string]any{"session_id": created.SessionID}, &result)
	if !result.Reversed || result.WindowID != windows[1].ID.String() {
		t.Fatalf("expected second window: %+v", result)
	}
	call("focus_history.reverse", map[string]any{"cursor": result.Cursor, "not_window_id": windows[1].ID}, &result)
	if !result.Reversed || result.WindowID != windows[0].ID.String() {
		t.Fatalf("expected first window: %+v", result)
	}
	var empty map[string]any
	call("focus_history.reverse", map[string]any{"cursor": result.Cursor}, &empty)
	if len(empty) != 1 || empty["reversed"] != false {
		t.Fatal(empty)
	}
	if _, err := client.Call(ctx, "focus_history.reverse", json.RawMessage(`{"cursor":-1}`)); err == nil || !strings.Contains(err.Error(), "bad_request") {
		t.Fatalf("expected cursor validation: %v", err)
	}
	if _, err := CallWithPayload(ctx, url, "focus_history.reverse", json.RawMessage(`{"session_id":"`+created.SessionID.String()+`"}`), nil); err == nil || !strings.Contains(err.Error(), "client is not attached") {
		t.Fatalf("expected attachment check: %v", err)
	}
}

func TestFixtureBlockOwnership(t *testing.T) {
	store, h, err := NewSessionControl(func(*http.Request) bool { return true }, FilesystemCreator(t.TempDir()))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	server := httptest.NewServer(h)
	defer server.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	url := server.URL + "/api/control"
	newClient := func() *ControlClient {
		t.Helper()
		client, err := OpenControl(ctx, url, nil)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = client.Close() })
		return client
	}
	call := func(c *ControlClient, method, input string, out any) {
		t.Helper()
		raw, err := c.Call(ctx, method, json.RawMessage(input))
		if err != nil {
			t.Fatal(method, err)
		}
		if out != nil {
			if err := json.Unmarshal(raw, out); err != nil {
				t.Fatal(err)
			}
		}
	}
	first, second := newClient(), newClient()
	var created sessionTarget
	call(first, "session.create", `{"initial_windows":[{"layout":{"block":{"flavor":"com.superlogical.fs.fs"}}}]}`, &created)
	fields := `"session_id":"` + created.SessionID.String() + `"`
	var a, b attachmentResult
	call(first, "session.attach", "{"+fields+"}", &a)
	if _, err := second.Call(ctx, "session.own_block", json.RawMessage("{"+fields+"}")); err == nil || !strings.Contains(err.Error(), "client is not attached") {
		t.Fatal(err)
	}
	call(second, "session.attach", "{"+fields+"}", &b)
	var owners ownershipResult
	expect := func(c *ControlClient, method, extra, owner string) {
		t.Helper()
		call(c, method, "{"+fields+extra+"}", &owners)
		if len(owners.Blocks) != 1 || owners.Blocks[0].Owner == nil || *owners.Blocks[0].Owner != owner {
			t.Fatal(owners)
		}
	}
	expect(first, "session.own_block", "", a.ClientID)
	expect(second, "session.own_block", `,"mode":"request"`, a.ClientID)
	expect(first, "session.disown_block", "", b.ClientID)
	var view sessionViewResult
	call(second, "session.view", "{"+fields+"}", &view)
	if got := view.Windows[0].Layers[0].Blocks[0].Owner; got != b.ClientID {
		t.Fatal(got)
	}
}

func TestFixtureConnectionAttachment(t *testing.T) {
	store, handler, err := NewSessionControl(func(*http.Request) bool { return true })
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	closed := make(chan struct{})
	handler.connectionContext = func(ctx context.Context, _ string) (context.Context, func(error), error) {
		ctx, cleanup := newConnectionScope(ctx)
		return ctx, func(error) { cleanup(); close(closed) }, nil
	}
	server := httptest.NewServer(handler)
	defer server.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	conn, _, err := websocket.Dial(ctx, server.URL+"/api/control", &websocket.DialOptions{Subprotocols: []string{ControlProtocol}})
	if err != nil {
		t.Fatal(err)
	}
	defer conn.CloseNow()
	revision := Revision
	if err := wsjson.Write(ctx, conn, ControlMessage{Type: "hello", APIRevision: &revision}); err != nil {
		t.Fatal(err)
	}
	if welcome, err := readControl(ctx, conn); err != nil || welcome.Type != "welcome" {
		t.Fatal(welcome, err)
	}
	call := func(method string, payload json.RawMessage) json.RawMessage {
		t.Helper()
		body, err := exchange(ctx, conn, method, method, payload)
		if err != nil {
			t.Fatal(err)
		}
		return body
	}
	raw := call("session.create", nil)
	var target sessionTarget
	if err := json.Unmarshal(raw, &target); err != nil {
		t.Fatal(err)
	}
	input, err := json.Marshal(target)
	if err != nil {
		t.Fatal(err)
	}
	attach := func() string {
		t.Helper()
		var result struct {
			ID   string            `json:"client_id"`
			View sessionViewResult `json:"view"`
		}
		if err := json.Unmarshal(call("session.attach", input), &result); err != nil || result.ID == "" || result.View.ID != target.SessionID {
			t.Fatal(result, err)
		}
		return result.ID
	}
	id := attach()
	if attach() != id {
		t.Fatal("connection identity changed")
	}
	sess, err := store.lookup(target.SessionID)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := sess.ConnectClient(id); err == nil {
		t.Fatal("client not attached")
	}
	call("session.detach", input)
	if _, err := sess.ConnectClient(id); err != nil {
		t.Fatal("client not detached:", err)
	}
	sess.DisconnectClient(id, false)
	if attach() != id {
		t.Fatal("connection identity changed after detach")
	}
	_ = conn.CloseNow()
	select {
	case <-closed:
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	if _, err := sess.ConnectClient(id); err != nil {
		t.Fatal("client not cleaned up:", err)
	}
}

func (testBlock) Close() error { return nil }

func (testBlock) CallAPI(_ context.Context, name string, _ json.RawMessage) (any, error) {
	return map[string]string{"title": name}, nil
}

func TestPlacementMethods(t *testing.T) {
	store, h, err := NewSessionControl(func(*http.Request) bool { return true }, session.WithCreator("fixture", func(context.Context, session.BlockRecord) (session.BlockImplementation, error) {
		return testBlock{}, nil
	}))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	srv := httptest.NewServer(h)
	defer srv.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	call := func(method string, args any, out any) {
		t.Helper()
		payload, err := json.Marshal(args)
		if err != nil {
			t.Fatal(err)
		}
		raw, err := CallWithPayload(ctx, srv.URL+"/api/control", method, payload, nil)
		if err != nil {
			t.Fatal(err)
		}
		if err = json.Unmarshal(raw, out); err != nil {
			t.Fatal(err)
		}
	}
	var target sessionTarget
	call("session.create", json.RawMessage(`{"initial_windows":[{"layout":{"split":{"direction":"horizontal","before":{"block":{"flavor":"fixture.Shell"}},"after":{"block":{"flavor":"fixture.Shell"}}}}},{"layout":{"block":{"flavor":"fixture.Shell"}}}]}`), &target)
	var view sessionViewResult
	call("session.view", target, &view)
	window := view.Windows[0]
	left := window.Layers[0].Blocks[0].ID
	right := window.Layers[0].Blocks[1].ID
	move := view.Windows[1].Layers[0].Blocks[0].ID
	var rev revisionResult
	call("session.resize_pane", map[string]any{"session_id": target.SessionID, "direction": "horizontal", "before_block_id": left, "after_block_id": right, "ratio": .3}, &rev)
	call("session.focus_block", map[string]any{"session_id": target.SessionID, "block_id": left}, &rev)
	call("session.focus_direction", map[string]any{"session_id": target.SessionID, "direction": "left", "wrap": true}, &rev)
	call("session.view", target, &view)
	if w := view.Windows[0]; w.Focused != right || w.Layers[0].Layout.Split.Ratio != .3 {
		t.Fatal(w)
	}
	var result session.MoveBlockResult
	call("session.move_block", map[string]any{"session_id": target.SessionID, "block_id": move, "anchor_block_id": right, "direction": "vertical", "side": "before", "ratio": .4}, &result)
	call("session.view", target, &view)
	if len(view.Windows) != 1 || view.Windows[0].Focused != move || result.Created.IsZero() || !result.Removed.IsZero() {
		t.Fatal(view, result)
	}
	var reply map[string]string
	call("block.method", map[string]any{"session_id": target.SessionID, "block_id": move, "method": "title"}, &reply)
	if reply["title"] != "title" {
		t.Fatal(reply)
	}
	call("block.close", map[string]any{"session_id": target.SessionID, "window_id": window.ID}, &rev)
	call("session.view", target, &view)
	if len(view.Windows[0].Layers[0].Blocks) != 2 {
		t.Fatal(view)
	}
	type layerResult struct {
		ID string `json:"layer_id"`
	}
	var a, b layerResult
	call("session.float_block", map[string]any{"session_id": target.SessionID, "block_id": left, "bounds": []float64{.1, .1, .5, .5}}, &a)
	call("session.new_layer", map[string]any{"session_id": target.SessionID, "bounds": []float64{0, 0, .5, .5}, "layout": map[string]any{"block": map[string]string{"flavor": "fixture.Shell"}}}, &b)
	call("session.raise_layer", map[string]any{"session_id": target.SessionID, "layer_id": a.ID}, &rev)
	call("session.lower_layer", map[string]any{"session_id": target.SessionID, "layer_id": a.ID, "relative_layer_id": b.ID}, &rev)
	call("session.resize_layer", map[string]any{"session_id": target.SessionID, "layer_id": b.ID, "bounds": []float64{0, 0, .25, .25}}, &rev)
	call("session.set_layer_state", map[string]any{"session_id": target.SessionID, "layer_id": a.ID, "state": "minimized"}, &rev)
	call("session.view", target, &view)
	layers := view.Windows[0].Layers
	if len(layers) != 3 || layers[1].ID.String() != a.ID || layers[1].State != "minimized" || layers[2].Bounds != (viewBounds{0, 0, .25, .25}) {
		t.Fatal(layers)
	}
	call("session.set_layer_state", map[string]any{"session_id": target.SessionID, "layer_id": a.ID, "state": "normal", "focus": true}, &rev)
	call("session.view", target, &view)
	if view.Windows[0].Focused != left || view.Windows[0].Layers[2].ID.String() != a.ID {
		t.Fatal(view)
	}
	call("session.close_layer", map[string]any{"session_id": target.SessionID, "layer_id": a.ID}, &rev)
	call("session.view", target, &view)
	if len(view.Windows[0].Layers) != 2 {
		t.Fatal(view)
	}
	var destination sessionTarget
	call("session.create", json.RawMessage(`{}`), &destination)
	var transfer struct {
		Revision   uint64 `json:"revision"`
		ToRevision uint64 `json:"to_revision"`
	}
	call("session.transfer_window", map[string]any{
		"session_id": target.SessionID, "window_id": window.ID,
		"to_session_id": destination.SessionID, "focus": true,
	}, &transfer)
	view = sessionViewResult{}
	call("session.view", target, &view)
	if len(view.Windows) != 0 {
		t.Fatal(view)
	}
	call("session.view", destination, &view)
	if len(view.Windows) != 1 || view.Active != window.ID || transfer.ToRevision == 0 {
		t.Fatal(view, transfer)
	}
}

func TestFixtureClientAndStatus(t *testing.T) {
	store, h, err := NewSessionControl(func(*http.Request) bool { return true })
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	srv := httptest.NewServer(h)
	defer srv.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	c, err := OpenControl(ctx, srv.URL+"/api/control", nil)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	call := func(method string, input string, out any) {
		t.Helper()
		raw, err := c.Call(ctx, method, json.RawMessage(input))
		if err != nil {
			t.Fatal(err)
		}
		if err = json.Unmarshal(raw, out); err != nil {
			t.Fatal(err)
		}
	}
	var target sessionTarget
	call("session.create", "{}", &target)
	payload, _ := json.Marshal(target)
	call("session.attach", string(payload), &struct{}{})
	call("client.set_label", `{"label":"studio"}`, &struct{}{})
	var clients fixtureClients
	call("session.list_clients", string(payload), &clients)
	if len(clients.Clients) != 1 || clients.Clients[0].Info.Label != "studio" {
		t.Fatal(clients)
	}
	var inspected struct {
		Client fixtureClient `json:"client"`
	}
	call("client.inspect", `{"client_id":"`+clients.Clients[0].ID+`"}`, &inspected)
	if inspected.Client.ID != clients.Clients[0].ID {
		t.Fatal(inspected)
	}
	call("client.list", `{"kinds":["app"]}`, &clients)
	if len(clients.Clients) != 0 {
		t.Fatal(clients)
	}
	var status map[string]any
	call("server.status", "{}", &status)
	if status["session_count"] != float64(1) || status["instance_id"] == "" {
		t.Fatal(status)
	}
	call("server.version", "{}", &status)
	if status["rex_version"] != "fixture" {
		t.Fatal(status)
	}
	call("server.whoami", "{}", &struct{ Principal fixturePrincipal }{})
}

func TestControlReconnectPreservesClientAndAttachment(t *testing.T) {
	store, handler, err := NewSessionControl(func(*http.Request) bool { return true })
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	srv := httptest.NewServer(handler)
	defer srv.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	dial := func(token string) (*websocket.Conn, *welcomeClient) {
		t.Helper()
		conn, _, err := websocket.Dial(ctx, srv.URL+"/api/control", &websocket.DialOptions{Subprotocols: []string{ControlProtocol}})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = conn.CloseNow() })
		if err := wsjson.Write(ctx, conn, map[string]any{
			"type": "hello", "api_revision": Revision, "reconnect_token": token,
		}); err != nil {
			t.Fatal(err)
		}
		msg, err := readControl(ctx, conn)
		if err != nil || msg.Type != "welcome" || msg.Client == nil || msg.Client.Token == "" {
			t.Fatal("expected WELCOME with a reconnect token", err)
		}
		return conn, msg.Client
	}
	call := func(conn *websocket.Conn, method string, args any, out any) {
		t.Helper()
		payload, err := json.Marshal(args)
		if err != nil {
			t.Fatal(err)
		}
		raw, err := exchange(ctx, conn, "1", method, payload)
		if err != nil {
			t.Fatal(method, err)
		}
		if err := json.Unmarshal(raw, out); err != nil {
			t.Fatal(method, err)
		}
	}
	initial, welcome := dial("")
	var target sessionTarget
	call(initial, "session.create", struct{}{}, &target)
	var attachment attachmentResult
	call(initial, "session.attach", target, &attachment)
	if attachment.ClientID != welcome.ID {
		t.Fatal("the attached client does not match WELCOME")
	}
	observer, _ := dial("")
	var before fixtureClients
	call(observer, "session.list_clients", target, &before)
	if len(before.Clients) != 1 {
		t.Fatal("expected exactly one attached client")
	}
	_ = initial.CloseNow()
	for {
		var clients fixtureClients
		call(observer, "session.list_clients", target, &clients)
		if len(clients.Clients) == 1 && clients.Clients[0].State == "lost" &&
			clients.Clients[0].LostAt != nil && clients.Clients[0].ID == welcome.ID {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	resumed, next := dial(welcome.Token)
	if !next.Resumed || next.ID != welcome.ID {
		t.Fatal("reconnect did not preserve the client ID")
	}
	var after fixtureClients
	call(observer, "session.list_clients", target, &after)
	if len(after.Clients) != 1 || after.Clients[0].ID != welcome.ID ||
		after.Clients[0].State != "connected" || after.Clients[0].LostAt != nil ||
		!after.Clients[0].Connected.Equal(before.Clients[0].Connected) {
		t.Fatal("reconnect did not restore the original attachment", after)
	}
	if err := resumed.Close(websocket.StatusNormalClosure, ""); err != nil {
		t.Fatal(err)
	}
	for {
		call(observer, "session.list_clients", target, &after)
		if len(after.Clients) == 0 {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func TestFixtureTailscaleDisable(t *testing.T) {
	store, handler, err := NewSessionControl(func(*http.Request) bool { return true })
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	value, err := handler.Methods["server.tailscale.disable"](context.Background(), nil)
	raw, _ := json.Marshal(value)
	if err != nil || string(raw) != `{"tailscale":{"allow_tailnet_members":false,"state":"disabled"}}` {
		t.Fatal(string(raw), err)
	}
	for _, name := range []string{"enable", "disable", "login", "logout", "rename"} {
		ctx := SetTailnetPrincipal(context.Background(), "test")
		_, err := handler.dispatch(ctx, ControlMessage{Method: "server.tailscale." + name}, Revision, nil)
		if err == nil || newControlError(err).Code != "forbidden" {
			t.Fatalf("tailnet caller was not refused for %s: %v", name, err)
		}
	}
}

func TestBootstrapAndLiveEvents(t *testing.T) {
	store, handler, err := NewSessionControl(func(*http.Request) bool { return true })
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	srv := httptest.NewServer(handler)
	defer srv.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	url := srv.URL + "/api/control"
	for _, label := range []string{"first", "preferred"} {
		if _, err := CallWithPayload(ctx, url, "session.create", json.RawMessage(`{"label":"`+label+`"}`), nil); err != nil {
			t.Fatal(err)
		}
	}
	store.mu.RLock()
	first := store.sessions[0].ID()
	preferred := store.sessions[1].ID().String()
	store.mu.RUnlock()
	client, err := OpenControl(ctx, url, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	raw, err := client.Call(ctx, "session.bootstrap", json.RawMessage(`{"event_scope":"session","preferred_session_id":"`+preferred+`"}`))
	if err != nil || !strings.Contains(string(raw), `"selected_session":{"session":{"session_id":"`+preferred) {
		t.Fatal(string(raw), err)
	}
	if _, err := store.events.Publish("session_event", map[string]any{
		"session_id": first,
		"event":      map[string]any{"type": "block_event"},
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := CallWithPayload(ctx, url, "session.create", json.RawMessage(`{"label":"later"}`), nil); err != nil {
		t.Fatal(err)
	}
	event, err := client.ReadEvent(ctx)
	if err != nil || event.Method != "session_created" || event.Seq == nil || *event.Seq != 1 || !strings.Contains(string(event.Payload), `"label":"later"`) {
		t.Fatal(event, err)
	}
}

func TestFixtureCreatorDiscovery(t *testing.T) {
	store, handler, err := NewSessionControl(func(*http.Request) bool { return true }, FilesystemCreator(t.TempDir()))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	srv := httptest.NewServer(handler)
	defer srv.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	url := srv.URL + "/api/control"
	discovery, err := Call(ctx, url, "block_creator.list", nil)
	if err != nil || !strings.Contains(string(discovery), `"flavor":"com.superlogical.fs.fs"`) || strings.Contains(string(discovery), "com.superlogical.terminal") {
		t.Fatal(string(discovery), err)
	}
	created, err := Call(ctx, url, "session.create", nil)
	if err != nil {
		t.Fatal(err)
	}
	discovery, err = CallWithPayload(ctx, url, "session.help", created, nil)
	if err != nil || !strings.Contains(string(discovery), `"http":`) || !strings.Contains(string(discovery), `"creator":"com.superlogical.fs"`) || strings.Contains(string(discovery), `"creator":"com.superlogical.terminal"`) || strings.Contains(string(discovery), `"name":"server.status"`) {
		t.Fatal(len(discovery), err)
	}
}

func TestTerminalCreatorDiscovery(t *testing.T) {
	store, handler, err := NewSessionControl(func(*http.Request) bool { return true }, TerminalCreator())
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	options, err := session.New(TerminalCreator())
	if err != nil {
		t.Fatal(err)
	}
	defer options.Close()
	for creator := range options.Creators() {
		var method struct {
			Description string          `json:"description"`
			Input       json.RawMessage `json:"input_schema"`
			Output      json.RawMessage `json:"output_schema"`
		}
		if err := json.Unmarshal(creator.DescribeAPI()["format"], &method); err != nil ||
			method.Description == "" || len(method.Input) == 0 || len(method.Output) == 0 {
			t.Fatalf("terminal format descriptor = %+v, %v", method, err)
		}
	}
	srv := httptest.NewServer(handler)
	defer srv.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	data, err := Call(ctx, srv.URL+"/api/control", "block_creator.list", nil)
	if err != nil {
		t.Fatal(err)
	}
	var list struct {
		Creators []struct {
			Title   string
			Flavors []struct {
				Flavor, Title string
				OptionsSchema struct {
					Properties map[string]json.RawMessage
				} `json:"options_schema"`
			}
		}
	}
	if err := json.Unmarshal(data, &list); err != nil {
		t.Fatal(err)
	}
	if len(list.Creators) != 1 || list.Creators[0].Title != "Terminal" || len(list.Creators[0].Flavors) != 1 {
		t.Fatal(string(data))
	}
	flavor := list.Creators[0].Flavors[0]
	if flavor.Flavor != "com.superlogical.terminal.shell" || flavor.Title != "Shell" ||
		len(flavor.OptionsSchema.Properties["env"]) == 0 {
		t.Fatal(flavor)
	}
}

func TestFixtureTargets(t *testing.T) {
	store, handler, err := NewSessionControl(func(*http.Request) bool { return true }, FilesystemCreator(t.TempDir()))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	srv := httptest.NewServer(handler)
	defer srv.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	url := srv.URL + "/api/control"
	call := func(method, input string, out any) {
		t.Helper()
		raw, err := CallWithPayload(ctx, url, method, json.RawMessage(input), nil)
		if err != nil {
			t.Fatal(err)
		}
		if err := json.Unmarshal(raw, out); err != nil {
			t.Fatal(err)
		}
	}
	var created sessionTarget
	call("session.create", `{"label":"Work","initial_windows":[{"window_label":"Editor","layout":{"block":{"flavor":"com.superlogical.fs.fs","label":"Files"}}},{"window_label":"1","layout":{"block":{"flavor":"com.superlogical.fs.fs","label":"Archive"}}}]}`, &created)
	id := created.SessionID.String()
	var result struct{ Results []targetResult }
	call("target.resolve", `{"kinds":["window"],"queries":["1","EDITOR","missing"],"context":{"session_id":"`+id+`"}}`, &result)
	if len(result.Results) != 3 || result.Results[0].Target == nil || result.Results[0].Target.Ordinal != 2 || result.Results[1].Status != "resolved" || result.Results[2].Status != "not_found" {
		t.Fatal(result)
	}
	call("target.resolve", `{"kinds":["block"],"queries":["","files"],"scope":{"window":"Editor"}}`, &result)
	if len(result.Results) != 2 || result.Results[0].Target == nil || result.Results[0].Target.Label != "Files" {
		t.Fatal(result)
	}
	var completion struct{ Completions []targetCompletion }
	call("target.complete", `{"kinds":["block"],"prefix":" FI "}`, &completion)
	if len(completion.Completions) != 1 || completion.Completions[0].Value != "Files" {
		t.Fatal(completion)
	}
}

func TestSessionControlLifecycle(t *testing.T) {
	s, handler, err := NewSessionControl(func(*http.Request) bool { return true },
		session.WithCreator("fixture", func(context.Context, session.BlockRecord) (session.BlockImplementation, error) {
			return testBlock{}, nil
		}), session.WithCreator("com.superlogical.terminal", func(context.Context, session.BlockRecord) (session.BlockImplementation, error) {
			return testBlock{}, nil
		}))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	server := httptest.NewServer(handler)
	defer server.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	call := func(method string, args any, result any) {
		t.Helper()
		if _, ok := handler.Registry.Lookup(method); !ok {
			t.Fatalf("missing descriptor: %s", method)
		}
		data, err := json.Marshal(args)
		if err != nil {
			t.Fatal(err)
		}
		reply, err := CallWithPayload(ctx, server.URL+"/api/control", method, data, nil)
		if err != nil {
			t.Fatalf("%s: %v", method, err)
		}
		if err := json.Unmarshal(reply, result); err != nil {
			t.Fatal(err)
		}
	}
	var created sessionTarget
	call("session.create", map[string]string{"label": "work"}, &created)
	var list sessionListResult
	call("session.list", struct{}{}, &list)
	if len(list.Sessions) != 1 || list.Sessions[0].ID != created.SessionID || list.Sessions[0].Label != "work" {
		t.Fatal(list)
	}
	args := map[string]any{"session_id": created.SessionID, "window_label": "shell", "layout": map[string]any{"block": map[string]string{"flavor": "fixture.Shell"}}}
	var window newWindowResult
	call("session.new_window", args, &window)
	if len(window.BlockIDs) != 1 || window.WindowID.IsZero() {
		t.Fatal(window)
	}
	var view sessionViewResult
	call("session.view", created, &view)
	if view.Active != window.WindowID || len(view.Windows) != 1 || view.Windows[0].Layers[0].Layout.BlockID != window.BlockIDs[0] {
		t.Fatal(view)
	}
	var rev revisionResult
	call("session.detach_block", blockTarget{created, window.BlockIDs[0]}, &rev)
	var blocks struct{ Blocks []blockView }
	call("session.list_blocks", created, &blocks)
	if len(blocks.Blocks) != 1 || blocks.Blocks[0].Placement != "detached" || rev.Revision <= view.Revision {
		t.Fatal(blocks, rev)
	}
	call("session.destroy", created, &struct{}{})
	payload, _ := json.Marshal(created)
	if _, err = CallWithPayload(ctx, server.URL+"/api/control", "session.view", payload, nil); err == nil || err.Error() != "session_not_found" {
		t.Fatal(err)
	}
	if _, err = CallWithPayload(ctx, server.URL+"/api/control", "session.create", json.RawMessage(`{"unexpected":true}`), nil); err == nil || !strings.Contains(err.Error(), "bad_request") {
		t.Fatal(err)
	}
	call("session.create", json.RawMessage(`{"initial_windows":[{"layout":{"split":{"direction":"horizontal","ratio":0.25,"before":{"block":{"flavor":"fixture.Shell"}},"after":{"block":{"flavor":"fixture.Shell"}}}}}]}`), &created)
	call("session.view", created, &view)
	layer := view.Windows[0].Layers[0]
	if len(layer.Blocks) != 2 || layer.Layout.Split.Before.Rect != (viewBounds{0, 0, .25, 1}) || layer.Layout.Split.After.Rect != (viewBounds{.25, 0, .75, 1}) {
		t.Fatal(layer)
	}
	var split struct {
		BlockIDs []string `json:"block_ids"`
		SplitIDs []string `json:"split_ids"`
	}
	call("session.new_split", map[string]any{
		"session_id": created.SessionID, "direction": "vertical", "side": "after", "focus": true,
		"layout": map[string]any{"block": map[string]string{"flavor": "fixture.Shell"}},
	}, &split)
	call("session.view", created, &view)
	windowView := view.Windows[0]
	if len(split.BlockIDs) != 1 || len(split.SplitIDs) != 1 || windowView.Focused.String() != split.BlockIDs[0] || windowView.Layers[0].Layout.Split.Before.Split.ID.String() != split.SplitIDs[0] {
		t.Fatal(split, windowView)
	}
	group := windowView.Layers[0].Layout.Split.ID.String()
	var groupSplit struct {
		AnchorID string   `json:"anchor_id"`
		BlockIDs []string `json:"block_ids"`
		SplitIDs []string `json:"split_ids"`
	}
	call("session.new_split", map[string]any{
		"session_id": created.SessionID, "anchor_id": group, "direction": "horizontal", "side": "after",
		"layout": map[string]any{"block": map[string]string{"flavor": "fixture.Shell"}},
	}, &groupSplit)
	call("session.view", created, &view)
	root := view.Windows[0].Layers[0].Layout.Split
	if groupSplit.AnchorID != group || len(groupSplit.BlockIDs) != 1 || len(groupSplit.SplitIDs) != 1 ||
		root.ID.String() != groupSplit.SplitIDs[0] || root.Before.Split == nil || root.Before.Split.ID.String() != group ||
		root.After.BlockID.String() != groupSplit.BlockIDs[0] {
		t.Fatal(groupSplit, root)
	}
	var terminal struct {
		BlockID string `json:"block_id"`
	}
	call("session.new_block", map[string]any{"session_id": created.SessionID, "flavor": "com.superlogical.terminal.shell"}, &terminal)
	var title map[string]string
	call("com.superlogical.terminal.title", map[string]any{"session_id": created.SessionID, "block_id": terminal.BlockID}, &title)
	if title["title"] != "title" {
		t.Fatal(title)
	}
	input, _ := json.Marshal(map[string]any{"session_id": created.SessionID, "block_id": split.BlockIDs[0]})
	if _, err := CallWithPayload(ctx, server.URL+"/api/control", "com.superlogical.terminal.title", input, nil); err == nil || !strings.Contains(err.Error(), "method not found") {
		t.Fatal(err)
	}
}
