package http

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"
)

func TestRegistryMatchesWireSchema(t *testing.T) {
	source, err := os.ReadFile("../api-schema.json")
	if err != nil {
		t.Fatal(err)
	}
	registry, err := NewRegistry()
	if err != nil {
		t.Fatal(err)
	}
	if registry.Len() != 107 || !bytes.Equal(registry.schema, source) {
		t.Fatal("wire registry is incomplete or out of date")
	}
	for _, name := range []string{"server.status", "com.superlogical.fs.download_begin"} {
		entry, ok := registry.Lookup(name)
		if !ok || len(entry.Output) == 0 {
			t.Fatalf("missing output schema for %s", name)
		}
	}
	srv := httptest.NewServer(Control{Registry: registry, Authorize: func(*http.Request) bool { return true }})
	defer srv.Close()
	resp, err := srv.Client().Get(srv.URL + "/api/help")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(resp.Body)
	if resp.StatusCode != 200 || err != nil || !bytes.Equal(raw, source) {
		t.Fatalf("help: %d %v", resp.StatusCode, err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	payload, err := Call(ctx, srv.URL+"/api/control", "help.all", nil)
	var discovery map[string]json.RawMessage
	if err != nil || json.Unmarshal(payload, &discovery) != nil || len(discovery["methods"]) == 0 || len(discovery["block_types"]) == 0 || discovery["http"] != nil {
		t.Fatalf("help.all failed: %v", err)
	}
	if _, err := Call(ctx, srv.URL+"/api/control", "session.create", nil); err == nil || err.Error() != "method not implemented: session.create" {
		t.Fatal(err)
	}
	for _, page := range []struct{ path, contentType, heading string }{
		{"/llms.txt", "text/plain", "## server.status"},
		{"/llms.html", "text/html", "<h2>server.status</h2>"},
	} {
		response, err := srv.Client().Get(srv.URL + page.path)
		if err != nil {
			t.Fatal(err)
		}
		body, err := io.ReadAll(response.Body)
		response.Body.Close()
		if err != nil || response.StatusCode != 200 || !strings.HasPrefix(response.Header.Get("Content-Type"), page.contentType) || !strings.Contains(string(body), page.heading) {
			t.Fatalf("%s: status %d, expected %q: %v", page.path, response.StatusCode, page.heading, err)
		}
	}
}
