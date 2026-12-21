package cli

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

type pairedRoundTrip func(*http.Request) (*http.Response, error)

func (f pairedRoundTrip) RoundTrip(req *http.Request) (*http.Response, error) { return f(req) }

func TestPairedWebSocketProxyRoutes(t *testing.T) {
	var requests []string
	handler := pairedWebSockets(pairedRoundTrip(func(req *http.Request) (*http.Response, error) {
		requests = append(requests, req.URL.String())
		if req.Host != "rex" {
			t.Errorf("unexpected host: %s", req.Host)
		}
		w := httptest.NewRecorder()
		w.WriteHeader(http.StatusOK)
		return w.Result(), nil
	}))
	for _, tc := range []struct {
		path string
		code int
	}{
		{"/api/control", 200},
		{"/api/data", 200},
		{"/api/pairing", 404},
	} {
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, httptest.NewRequest("GET", "http://localhost"+tc.path, nil))
		if w.Code != tc.code {
			t.Errorf("%s: status %d, want %d", tc.path, w.Code, tc.code)
		}
	}
	if len(requests) != 2 || requests[0] != "http://rex/api/control" || requests[1] != "http://rex/api/data" {
		t.Fatalf("unexpected upstream requests: %v", requests)
	}
}
