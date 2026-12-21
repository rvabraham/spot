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

func TestMinimumVersion(t *testing.T) {
	for _, tt := range []struct {
		version string
		allowed bool
	}{
		{"(devel)", false},
		{"v1.1.0-preview.9", false},
		{"v1.1.0-preview.10", true},
		{"v1.1.0", true},
	} {
		t.Run(tt.version, func(t *testing.T) {
			p := Policy{buildVersion: tt.version}
			if err := p.decode([]byte(`{"version":1,"minimum_version":"1.1.0-preview.10"}`)); err != nil {
				t.Fatal(err)
			}
			for _, err := range []error{p.AllowTailscale(), p.AllowPairing(), p.AllowAnonymous()} {
				if (err == nil) != tt.allowed {
					t.Fatalf("restriction: %v, wanted allowed=%t", err, tt.allowed)
				}
			}
			if n := len(p.FilterOrigins([]string{"example.net"})); (n == 1) != tt.allowed {
				t.Fatalf("%d allowed origin patterns, wanted allowed=%t", n, tt.allowed)
			}
		})
	}
	for _, malformed := range []string{`null`, `"1.1"`, `""`, `123`} {
		var p Policy
		if err := p.decode([]byte(`{"version":1,"minimum_version":` + malformed + `}`)); err == nil {
			t.Fatalf("accepted invalid minimum_version %s", malformed)
		}
	}
}
