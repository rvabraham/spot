package http

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"testing"
	"time"

	"github.com/rvabraham/spot/server/internal/localendpoint"
	"github.com/rvabraham/spot/server/internal/session"
)

func TestPreviewPluginRuntime(t *testing.T) {
	if os.Getenv("SPOT_TEST_PLUGIN_RUNTIME") == "1" {
		os.Exit(runPluginSample())
	}
	if runtime.GOOS != "darwin" && runtime.GOOS != "linux" {
		t.Skip("sample requires Unix sockets and inherited pipes")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	state := t.TempDir()
	config := filepath.Join(state, "init.lua")
	if err := os.WriteFile(config, fmt.Appendf(nil, "rex.plugin({name='test.sample', command={%q, '-test.run=^TestPreviewPluginRuntime$'}, env={SPOT_TEST_PLUGIN_RUNTIME='1'}})\n", exe), 0600); err != nil {
		t.Fatal(err)
	}
	open := func(records []*session.Record) (*SessionControl, localendpoint.Endpoint, func()) {
		t.Helper()
		store, handler, err := NewSessionControlRevision(func(*http.Request) bool { return true }, PreviewRevision,
			session.WithSnapshotDecoder(func(_ context.Context, b []byte) error {
				if !IsPluginSnapshot(b) {
					return fmt.Errorf("unexpected snapshot format")
				}
				return nil
			}))
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(store.Close)
		store.SetConfigPath(config, nil)
		if _, err := store.reloadConfig(ctx, struct{}{}); err != nil {
			t.Fatal(err)
		}
		if err := store.LoadPlugins(ctx, state, slog.New(slog.NewTextHandler(io.Discard, nil))); err != nil {
			t.Fatal(err)
		}
		if err := store.RestoreRecords(ctx, records); err != nil {
			t.Fatal(err)
		}
		dir, err := os.MkdirTemp("/tmp", "spot-plugin-test-")
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.RemoveAll(dir) })
		endpoint := localendpoint.Endpoint{Network: "unix", Address: filepath.Join(dir, "s")}
		listener, err := endpoint.Listen(0600)
		if err != nil {
			t.Fatal(err)
		}
		srv := &http.Server{Handler: handler, ConnContext: SetPeerPrincipal}
		deferClose := func() { _ = srv.Close(); _ = listener.Close() }
		t.Cleanup(deferClose)
		go func() { _ = srv.Serve(listener) }()
		return store, endpoint, deferClose
	}
	store, endpoint, closeServer := open(nil)
	client, err := OpenLocalControl(ctx, endpoint, PreviewRevision)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { client.Close() }()
	call := func(method string, args, out any) {
		t.Helper()
		request, err := json.Marshal(args)
		if err != nil {
			t.Fatal(err)
		}
		response, err := client.Call(ctx, method, request)
		if err != nil {
			t.Fatal(method, err)
		}
		if out != nil {
			if err := json.Unmarshal(response, out); err != nil {
				t.Fatal(method, err)
			}
		}
	}
	var creators struct {
		Creators []struct{ Name, Plugin string }
	}
	call("block_creator.list", struct{}{}, &creators)
	found := false
	for _, creator := range creators.Creators {
		found = found || creator.Name == "test.sample" && creator.Plugin == "test.sample"
	}
	if !found {
		t.Fatalf("sample creator missing: %+v", creators)
	}
	var created struct {
		sessionTarget
		Initial []newWindowResult `json:"initial_windows"`
	}
	call("session.create", map[string]any{"initial_windows": []any{
		map[string]any{"layout": map[string]any{"block": map[string]string{"flavor": "test.sample.sample"}}},
	}}, &created)
	call("session.attach", created.sessionTarget, nil)
	block := created.Initial[0].BlockIDs[0]
	read := func() string {
		t.Helper()
		var counter string
		call("block.method", map[string]any{"session_id": created.SessionID, "block_id": block, "method": "read"}, &counter)
		return counter
	}
	if got := read(); got != "17" {
		t.Fatalf("initial state: %q", got)
	}
	call("block.event", map[string]any{"session_id": created.SessionID, "block_id": block,
		"event": map[string]any{"type": "paste", "payload": map[string]string{"text": "saved by plugin event"}}}, nil)
	if got := read(); got != "saved by plugin event" {
		t.Fatalf("state after block.event: %q", got)
	}
	var ticket fileTicketResult
	call("data.connect", map[string]any{"session_id": created.SessionID, "block_id": block,
		"data_ref_id": "sample", "subprotocol": BytesProtocol}, &ticket)
	stream, err := OpenLocalBytes(ctx, endpoint, ticket.Ticket)
	if err != nil {
		t.Fatal(err)
	}
	defer stream.Close()
	if _, err := stream.Write([]byte("hello")); err != nil {
		t.Fatal(err)
	}
	if err := stream.CloseWrite(); err != nil {
		t.Fatal(err)
	}
	if got, err := io.ReadAll(stream); err != nil || string(got) != "echo:hello" {
		t.Fatalf("stream: %q (%v)", got, err)
	}
	before := store.plugins.status()[0]["pid"]
	var view sessionViewResult
	call("session.view", created.sessionTarget, &view)
	call("session.attach_all", map[string]string{"event_scope": "all"}, nil)
	call("server.plugin_restart", map[string]string{"name": "test.sample"}, nil)
	eventCtx, stopEvents := context.WithTimeout(ctx, 3*time.Second)
	defer stopEvents()
	var lifecycle []json.RawMessage
	pluginsChanged := false
	for {
		msg, err := client.ReadEvent(eventCtx)
		if err != nil {
			t.Fatalf("waiting for creator change (plugin status: %v): %v", store.plugins.status(), err)
		}
		if msg.Method == "plugins_changed" || msg.Method == "block_creators_changed" {
			var payload struct{ Generation uint64 }
			if err := json.Unmarshal(msg.Payload, &payload); err != nil || payload.Generation != 1 {
				t.Fatalf("%s: %s (%v)", msg.Method, msg.Payload, err)
			}
			if msg.Method == "plugins_changed" {
				pluginsChanged = true
				continue
			}
			if !pluginsChanged {
				t.Fatal("block_creators_changed arrived before plugins_changed")
			}
			break
		}
		if msg.Method == "session_event" {
			var envelope struct {
				sessionTarget
				Event json.RawMessage
			}
			if err := json.Unmarshal(msg.Payload, &envelope); err != nil {
				t.Fatal(err)
			}
			var kind struct{ Type string }
			if err := json.Unmarshal(envelope.Event, &kind); err != nil {
				t.Fatal(err)
			}
			if envelope.SessionID == created.SessionID && kind.Type != "client_connected" {
				lifecycle = append(lifecycle, envelope.Event)
			}
		}
	}
	want := fmt.Sprintf(`[
		{"type":"block_availability_changed","payload":{"block_id":%q,"availability":{"state":"unavailable","reason":"plugin_restarting","message":"the plugin is restarting"}}},
		{"type":"session_view_changed","payload":{"revision":%d}},
		{"type":"block_availability_changed","payload":{"block_id":%q,"availability":{"state":"unavailable","reason":"restoring","message":"the block is being restored"}}},
		{"type":"session_view_changed","payload":{"revision":%d}},
		{"type":"block_availability_changed","payload":{"block_id":%q}},
		{"type":"session_view_changed","payload":{"revision":%d}}
	]`, block.String(), view.Revision+1, block.String(), view.Revision+2, block.String(), view.Revision+3)
	got, err := json.Marshal(lifecycle)
	if err != nil {
		t.Fatal(err)
	}
	var gotJSON, wantJSON any
	if json.Unmarshal(got, &gotJSON) != nil || json.Unmarshal([]byte(want), &wantJSON) != nil || !reflect.DeepEqual(gotJSON, wantJSON) {
		t.Fatalf("restart lifecycle: %s; want %s", got, want)
	}
	for ctx.Err() == nil {
		after := store.plugins.status()[0]
		if after["pid"] != nil && after["pid"] != before && after["restarts"] == 1 {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if got := read(); got != "saved by plugin event" {
		t.Fatalf("state after plugin restart: %q", got)
	}
	records, err := store.Records(ctx)
	if err != nil {
		t.Fatal(err)
	}
	client.Close()
	closeServer()
	store.Close()
	_, endpoint, _ = open([]*session.Record{&records[0]})
	client, err = OpenLocalControl(ctx, endpoint, PreviewRevision)
	if err != nil {
		t.Fatal(err)
	}
	call("session.attach", created.sessionTarget, nil)
	if got := read(); got != "saved by plugin event" {
		t.Fatalf("saved state after server restart: %q", got)
	}
}

func runPluginSample() int {
	read := json.NewDecoder(os.NewFile(3, "requests"))
	write := json.NewEncoder(os.NewFile(4, "replies"))
	var state, endpoint string
	for {
		var msg pluginMessage
		if read.Decode(&msg) != nil {
			return 2
		}
		reply := pluginMessage{"type": "reply", "id": msg["id"], "result": struct{}{}}
		switch msg["type"] {
		case "hello":
			endpoint = msg["data_endpoint"].(string)
			reply = pluginMessage{"type": "welcome", "api_revision": PreviewRevision, "version": "sample",
				"creators": json.RawMessage(`[{"name":"test.sample","title":"Sample","description":"Sample","data_streams":true,"flavors":[{"name":"sample","title":"Sample","description":"Sample"}],"api":{"methods":{"read":{}}}}]`)}
		case "block.create":
			state = "17"
		case "block.call":
			reply["result"] = state
		case "block.event":
			event := msg["event"].(map[string]any)
			if event["type"] == "paste" {
				state = event["payload"].(map[string]any)["text"].(string)
			}
			continue
		case "block.snapshot":
			if os.WriteFile(filepath.Join(msg["dir"].(string), "state"), []byte(state), 0600) != nil {
				return 3
			}
		case "block.restore":
			result, err := os.ReadFile(filepath.Join(msg["dir"].(string), "state"))
			if err != nil {
				return 4
			}
			state = string(result)
		case "data.open":
			conn, err := net.Dial("unix", endpoint)
			if err != nil {
				return 5
			}
			token, err := base64.RawURLEncoding.DecodeString(msg["token"].(string))
			if err != nil {
				return 6
			}
			if _, err := conn.Write(append([]byte{1}, token...)); err != nil {
				return 7
			}
			go func() {
				defer conn.Close()
				input, err := io.ReadAll(conn)
				if err == nil {
					_, _ = conn.Write(append([]byte("echo:"), input...))
				}
			}()
		case "shutdown":
			return 0
		default:
			if msg["id"] == nil {
				continue
			}
		}
		if write.Encode(reply) != nil {
			return 8
		}
	}
}
