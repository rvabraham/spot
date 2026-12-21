package devicepolicy

import (
	"slices"
	"testing"
)

func TestRemoteRestrictions(t *testing.T) {
	var p Policy
	p.err = p.decode([]byte(`{
		// Pairing uses a distinct policy.
		"version": 1, "allow_tailscale": false, "websocket_origins": ["*.example.net",],
	}`))
	if p.err != nil || p.AllowTailscale() == nil || p.AllowPairing() != nil {
		t.Fatalf("%+v", p)
	}
	if got := p.FilterOrigins([]string{"*.EXAMPLE.NET", "app.example.net"}); !slices.Equal(got, []string{"*.EXAMPLE.NET"}) {
		t.Fatalf("patterns: %v", got)
	}
	p = Policy{}
	p.err = p.decode([]byte(`{"version":1,"allow_tailscale":null}`))
	if p.err == nil || p.AllowTailscale() == nil || p.AllowPairing() == nil || len(p.FilterOrigins([]string{"*.example.net"})) != 0 {
		t.Fatalf("invalid policy was not fail-closed: %+v", p)
	}
}
