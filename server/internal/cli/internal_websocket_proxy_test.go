package cli

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"
	"time"

	"github.com/coder/websocket"
)

func TestWebSocketProxyRoutesAndValidatesTLS(t *testing.T) {
	upstream := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := websocket.Accept(w, r, &websocket.AcceptOptions{Subprotocols: []string{"rex.control.v1", "rex.data.v1"}})
		if err == nil {
			defer conn.CloseNow()
			_ = conn.Write(r.Context(), websocket.MessageText, []byte(r.URL.Path))
		}
	}))
	defer upstream.Close()
	target, err := url.Parse(upstream.URL + "/")
	if err != nil || !isWebSocketProxyTarget(target) {
		t.Fatalf("rejected valid HTTPS target: %v", err)
	}
	for _, invalid := range []string{"ws://server", "https://user@server", "https://server/path", "https://server/?", "https://server/#fragment"} {
		if target, _ := url.Parse(invalid); isWebSocketProxyTarget(target) {
			t.Errorf("accepted invalid address %q", invalid)
		}
	}
	trusted := httptest.NewServer(proxiedWebSockets(target, upstream.Client().Transport))
	defer trusted.Close()
	untrusted := httptest.NewServer(proxiedWebSockets(target, http.DefaultTransport))
	defer untrusted.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	for _, route := range []string{"control", "data"} {
		path := "/api/" + route
		subprotocol := "rex." + route + ".v1"
		conn, _, err := websocket.Dial(ctx, trusted.URL+path, &websocket.DialOptions{Subprotocols: []string{subprotocol}})
		if err != nil {
			t.Fatal(err)
		}
		defer conn.CloseNow()
		if conn.Subprotocol() != subprotocol {
			t.Errorf("protocol = %q, want %q", conn.Subprotocol(), subprotocol)
		}
		_, content, err := conn.Read(ctx)
		if err != nil || string(content) != path {
			t.Errorf("message = %q: %v", content, err)
		}
	}
	for _, tc := range []struct {
		address string
		want    int
	}{{untrusted.URL + "/api/control", 502}, {trusted.URL + "/api/pairing", 404}} {
		conn, response, err := websocket.Dial(ctx, tc.address, nil)
		if conn != nil {
			_ = conn.CloseNow()
		}
		if err == nil || response == nil || response.StatusCode != tc.want {
			t.Errorf("proxy websocket error = %v with response %v, wanted status %d", err, response, tc.want)
		}
	}
}
