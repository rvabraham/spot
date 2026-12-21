package http

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"
	"github.com/rvabraham/spot/server/internal/netapi/control"
	"github.com/rvabraham/spot/server/internal/server"
)

func TestControlRevokesRemovedOrigin(t *testing.T) {
	var revoked atomic.Bool
	h := Control{
		Authorize:      func(*http.Request) bool { return true },
		OriginPatterns: []string{"https://app.example.test"},
		FilterOrigins: func(patterns []string) []string {
			if revoked.Load() {
				return nil
			}
			return patterns
		},
	}
	srv := httptest.NewServer(h)
	defer srv.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
	defer cancel()
	conn, _, err := websocket.Dial(ctx, srv.URL+"/api/control", &websocket.DialOptions{
		Subprotocols: []string{ControlProtocol},
		HTTPHeader:   http.Header{"Origin": []string{"https://app.example.test"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	defer conn.CloseNow()
	revision := Revision
	if err := wsjson.Write(ctx, conn, ControlMessage{Type: "hello", APIRevision: &revision}); err != nil {
		t.Fatal(err)
	}
	if _, err := readControl(ctx, conn); err != nil {
		t.Fatal(err)
	}
	revoked.Store(true)
	if _, err := readControl(ctx, conn); err == nil || ctx.Err() != nil {
		t.Fatalf("expected the server to close the connection before the deadline, got %v", err)
	}
}

func TestControlStatus(t *testing.T) {
	h := Control{Authorize: func(r *http.Request) bool { return r.Header.Get("Authorization") == "Bearer test" },
		Methods: map[string]Method{"server.status": func(context.Context, json.RawMessage) (any, error) { return map[string]bool{"ready": true}, nil }}}
	srv := httptest.NewServer(h)
	defer srv.Close()
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	url := srv.URL + "/api/control"
	if _, err := Call(ctx, url, "server.status", nil); err == nil {
		t.Fatal("anonymous request accepted")
	}
	data, err := Call(ctx, url, "server.status", http.Header{"Authorization": []string{"Bearer test"}})
	if err != nil || string(data) != `{"ready":true}` {
		t.Fatalf("%s %v", data, err)
	}
}

func TestControlHandshakeRefusal(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := websocket.Accept(w, r, &websocket.AcceptOptions{Subprotocols: []string{ControlProtocol}})
		if err == nil {
			_ = conn.Close(websocket.StatusPolicyViolation, "uid 0 is not in the account policy")
		}
	}))
	defer srv.Close()
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	_, err := OpenControl(ctx, srv.URL, nil)
	if websocket.CloseStatus(err) != websocket.StatusPolicyViolation ||
		err.Error() != "Error: server refused the connection: uid 0 is not in the account policy" {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestControlHTTPRefusal(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusForbidden)
		_, _ = io.WriteString(w, `{"error":"birch is not in the account policy","code":"account_not_listed"}`)
	}))
	defer srv.Close()
	_, err := OpenControl(context.Background(), srv.URL, nil)
	if err == nil || err.Error() != "Error: server refused the connection: birch is not in the account policy" {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestControlRejectsInvalidFrames(t *testing.T) {
	srv := httptest.NewServer(Control{Authorize: func(*http.Request) bool { return true }})
	defer srv.Close()
	for _, tt := range []struct {
		name string
		kind websocket.MessageType
		data []byte
		code websocket.StatusCode
	}{
		{"binary", websocket.MessageBinary, []byte("hello"), websocket.StatusUnsupportedData},
		{"invalid UTF-8", websocket.MessageText, []byte{0xff}, websocket.StatusInvalidFramePayloadData},
	} {
		t.Run(tt.name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
			defer cancel()
			conn, _, err := websocket.Dial(ctx, srv.URL+"/api/control", &websocket.DialOptions{Subprotocols: []string{ControlProtocol}})
			if err != nil {
				t.Fatal(err)
			}
			defer conn.CloseNow()
			if err := conn.Write(ctx, tt.kind, tt.data); err != nil {
				t.Fatal(err)
			}
			if _, _, err := conn.Read(ctx); websocket.CloseStatus(err) != tt.code {
				t.Fatalf("close = %v, want %v", err, tt.code)
			}
		})
	}
}

func TestControlRejectsRequestWithoutMethod(t *testing.T) {
	srv := httptest.NewServer(Control{Authorize: func(*http.Request) bool { return true }})
	defer srv.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	client, err := OpenControl(ctx, srv.URL+"/api/control", nil)
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	if _, err := client.Call(ctx, "", nil); websocket.CloseStatus(err) != websocket.StatusProtocolError {
		t.Fatalf("close = %v, want protocol error", err)
	}
}

func TestControlDispatchesOrderedRequestsInArrivalOrder(t *testing.T) {
	started := make(chan string, 2)
	release := make(chan struct{})
	srv := httptest.NewServer(Control{
		Authorize: func(*http.Request) bool { return true },
		Methods: map[string]Method{"ordered": func(ctx context.Context, payload json.RawMessage) (any, error) {
			started <- string(payload)
			if string(payload) == "1" {
				select {
				case <-release:
				case <-ctx.Done():
					return nil, ctx.Err()
				}
			}
			return struct{}{}, nil
		}},
	})
	defer srv.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	client, err := OpenControl(ctx, srv.URL+"/api/control", nil)
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	for _, id := range []string{"1", "2"} {
		if err := wsjson.Write(ctx, client.conn, ControlMessage{Type: "request", ID: id, Method: "ordered", Payload: json.RawMessage(id)}); err != nil {
			t.Fatal(err)
		}
	}
	select {
	case first := <-started:
		if first != "1" {
			t.Fatalf("first dispatched request = %q", first)
		}
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	close(release)
	select {
	case second := <-started:
		if second != "2" {
			t.Fatalf("second dispatched request = %q", second)
		}
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	for _, id := range []string{"1", "2"} {
		reply, err := readControl(ctx, client.conn)
		if err != nil || reply.ID != id || reply.Error != nil {
			t.Fatalf("reply for %s = %+v, %v", id, reply, err)
		}
	}
}

func TestControlNegotiatesRevisionAndReturnsStructuredErrors(t *testing.T) {
	h := Control{Authorize: func(*http.Request) bool { return true }}
	srv := httptest.NewServer(h)
	defer srv.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	conn, _, err := websocket.Dial(ctx, srv.URL+"/api/control", &websocket.DialOptions{
		Subprotocols: []string{ControlProtocol},
	})
	if err != nil {
		t.Fatal(err)
	}
	defer conn.CloseNow()
	maximum, minimum := Revision+4, Revision
	if err := wsjson.Write(ctx, conn, ControlMessage{Type: "hello", APIRevision: &maximum, APIMinRevision: &minimum}); err != nil {
		t.Fatal(err)
	}
	welcome, err := readControl(ctx, conn)
	if err != nil || welcome.Type != "welcome" || welcome.APIRevision == nil || *welcome.APIRevision != Revision {
		t.Fatalf("unexpected welcome: %+v, %v", welcome, err)
	}
	_, err = exchange(ctx, conn, "1", "missing.method", nil)
	if wire, ok := err.(*controlError); !ok || wire.Code != "method_not_found" || wire.Status != http.StatusNotFound ||
		wire.Message != `netapi: no handler for method "missing.method"` {
		t.Fatalf("unexpected error: %#v", err)
	}
}

func TestControlNegotiatesRevisionZero(t *testing.T) {
	srv := httptest.NewServer(Control{Authorize: func(*http.Request) bool { return true }})
	defer srv.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	zero := 0
	for _, max := range []*int{nil, &zero} {
		conn, _, err := websocket.Dial(ctx, srv.URL+"/api/control", &websocket.DialOptions{
			Subprotocols: []string{ControlProtocol},
		})
		if err != nil {
			t.Fatal(err)
		}
		defer conn.CloseNow()
		if err := wsjson.Write(ctx, conn, ControlMessage{Type: "hello", APIRevision: max}); err != nil {
			t.Fatal(err)
		}
		welcome, err := readControl(ctx, conn)
		if err != nil || welcome.Type != "welcome" || welcome.APIRevision != nil ||
			welcome.ServerRevision == nil || *welcome.ServerRevision != Revision {
			t.Fatalf("unexpected welcome: %+v, %v", welcome, err)
		}
		conn.CloseNow()
	}
}

func TestControlRefusesNonoverlappingRevision(t *testing.T) {
	ctx := context.Background()
	_, _, err := (Control{}).initializeControl(ctx, nil, []byte(`{"type":"hello","api_revision":32,"api_min_revision":32}`))
	var refused *control.RefusedError
	if !errors.As(err, &refused) || refused.WebSocketCloseStatus() != websocket.StatusPolicyViolation {
		t.Fatalf("unexpected refusal: %v", err)
	}
}

func TestPreviewControlRevision(t *testing.T) {
	store, h, err := NewSessionControlRevision(func(*http.Request) bool { return true }, PreviewRevision)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	srv := httptest.NewServer(h)
	defer srv.Close()
	for _, offered := range []int{0, Revision, PreviewRevision, PreviewRevision + 1} {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		func() {
			defer cancel()
			conn, _, err := websocket.Dial(ctx, srv.URL+"/api/control", &websocket.DialOptions{Subprotocols: []string{ControlProtocol}})
			if err != nil {
				t.Fatal(err)
			}
			defer conn.CloseNow()
			if err := wsjson.Write(ctx, conn, ControlMessage{Type: "hello", APIRevision: &offered}); err != nil {
				t.Fatal(err)
			}
			welcome, err := readControl(ctx, conn)
			if err != nil || welcome.ServerRevision == nil || *welcome.ServerRevision != PreviewRevision {
				t.Fatalf("unexpected welcome: %+v, %v", welcome, err)
			}
			if offered == 0 && welcome.APIRevision != nil ||
				offered != 0 && (welcome.APIRevision == nil || *welcome.APIRevision != min(offered, PreviewRevision)) {
				t.Fatalf("unexpected negotiated revision for %d: %+v", offered, welcome)
			}
			for _, method := range []string{"server.version", "server.status"} {
				raw, err := exchange(ctx, conn, method, method, nil)
				var result struct {
					Revision int `json:"api_revision"`
				}
				if err != nil || json.Unmarshal(raw, &result) != nil || result.Revision != PreviewRevision {
					t.Fatalf("%s: %s, %v", method, raw, err)
				}
			}
		}()
	}
}

func TestCoreControlAdmission(t *testing.T) {
	api := server.NewConfig(server.Config{Revision: Revision})
	defer api.Close()
	h, err := NewConfig(Config{
		API:       api,
		Authorize: func(*http.Request) bool { return true },
		Principal: func(*http.Request) server.StreamPrincipal {
			return server.StreamPrincipal{ClientID: "client:11111111-2222-4444-aaaa-bbbbbbbbbbbb"}
		},
		OriginPatterns: []string{"https://app.example.test"},
		Logger:         log.New(io.Discard, "", 0),
	})
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(h)
	defer srv.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	dial := func(origin string) (*websocket.Conn, *http.Response, error) {
		return websocket.Dial(ctx, srv.URL+"/api/control", &websocket.DialOptions{
			Subprotocols: []string{ControlProtocol},
			HTTPHeader:   http.Header{"Origin": []string{origin}},
		})
	}
	if conn, response, err := dial("https://other.example.test"); err == nil {
		conn.CloseNow()
		t.Fatal("untrusted origin admitted")
	} else if response == nil || response.StatusCode != http.StatusForbidden {
		t.Fatalf("unexpected origin rejection: %v", err)
	}
	conn, _, err := dial("https://app.example.test")
	if err != nil {
		t.Fatal(err)
	}
	defer conn.CloseNow()
	revision := Revision
	if err := wsjson.Write(ctx, conn, ControlMessage{Type: "hello", APIRevision: &revision}); err != nil {
		t.Fatal(err)
	}
	welcome, err := readControl(ctx, conn)
	if err != nil || welcome.Client == nil || welcome.Client.ID != "client:11111111-2222-4444-aaaa-bbbbbbbbbbbb" || welcome.Client.Token == "" {
		t.Fatalf("invalid welcome: %v", err)
	}
	if err := wsjson.Write(ctx, conn, ControlMessage{Type: "request", ID: "1", Method: "server.status"}); err != nil {
		t.Fatal(err)
	}
	for {
		response, err := readControl(ctx, conn)
		if err != nil {
			t.Fatal(err)
		}
		if response.Type == "event" {
			continue
		}
		if response.ID != "1" || response.Error != nil || len(response.Payload) == 0 {
			t.Fatalf("invalid status response: %v", response.Error)
		}
		break
	}
}
