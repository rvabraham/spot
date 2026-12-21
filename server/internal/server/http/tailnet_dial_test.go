package http

import (
	"context"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"

	"github.com/rvabraham/spot/server/internal/server"
)

type testOutboundController struct {
	server.TailscaleController
}

func (testOutboundController) DialOutbound(context.Context, string) (net.Conn, error) {
	return nil, &server.TailscaleError{Code: "conflict", Err: context.Canceled}
}

func TestTailnetDialAdmission(t *testing.T) {
	var store SessionControl
	store.tailscale = testOutboundController{}
	store.hosts.items = []map[string]json.RawMessage{
		{"endpoints": json.RawMessage(`["https://studio.example.ts.net:443","100.100.10.1"]`)},
	}
	for _, tc := range []struct {
		name, host, port, origin string
		local                    bool
		want                     int
	}{
		{"remote", "studio.example.ts.net", "443", "", false, http.StatusForbidden},
		{"browser", "studio.example.ts.net", "443", "http://localhost", true, http.StatusForbidden},
		{"non-tailnet", "example.com", "443", "", true, http.StatusBadRequest},
		{"unknown", "other.example.ts.net", "443", "", true, http.StatusForbidden},
		{"wrong port", "studio.example.ts.net", "80", "", true, http.StatusForbidden},
		{"matching name", "STUDIO.example.ts.net.", "443", "", true, http.StatusConflict},
		{"matching IP", "100.100.10.1", "80", "", true, http.StatusConflict},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := httptest.NewRequest(http.MethodGet, "/api/tailnet/dial?host="+tc.host+"&port="+tc.port, nil)
			r.Header.Set("Connection", "keep-alive, Upgrade")
			r.Header.Set("Upgrade", TailnetDialProtocol)
			if tc.origin != "" {
				r.Header.Set("Origin", tc.origin)
			}
			if tc.local {
				uid := os.Geteuid()
				r = r.WithContext(context.WithValue(r.Context(), fixturePrincipalKey{}, fixturePrincipal{Transport: "unix", UID: &uid}))
			}
			w := httptest.NewRecorder()
			store.TailnetDial(w, r)
			if w.Code != tc.want {
				t.Fatalf("status %d (want %d): %s", w.Code, tc.want, w.Body)
			}
		})
	}
}
