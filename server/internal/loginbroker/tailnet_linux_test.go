package loginbroker

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"testing"
)

func TestTailnetIdentity(t *testing.T) {
	sock := filepath.Join(t.TempDir(), "tailscaled.sock")
	ln, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	srv := http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/localapi/v0/status":
			fmt.Fprint(w, `{"TailscaleIPs":["100.64.0.1","fd7a:115c:a1e0::1"],"Self":{"ID":"one"}}`)
		case "/localapi/v0/whois":
			switch r.URL.Query().Get("addr") {
			case "100.64.0.2", "100.64.0.2:5000":
				fmt.Fprint(w, `{"Node":{"ID":2,"StableID":"two","Name":"birch.tail.test."},"UserProfile":{"ID":2,"LoginName":"birch"}}`)
			case "100.64.0.3:5000":
				fmt.Fprint(w, `{"Node":{"ID":3,"StableID":"three","Tags":["tag:dev"]},"UserProfile":{"LoginName":"ignored"}}`)
			default:
				http.NotFound(w, r)
			}
		default:
			http.NotFound(w, r)
		}
	})}
	go srv.Serve(ln)
	t.Cleanup(func() { _ = srv.Close() })
	tail, status, err := openTailnet(context.Background(), sock)
	if err != nil {
		t.Fatal(err)
	}
	defer tail.client.CloseIdleConnections()
	if addrs, err := status.bindAddresses(":8992"); err != nil ||
		!slices.Equal(addrs, []string{"100.64.0.1:8992", "[fd7a:115c:a1e0::1]:8992"}) {
		t.Fatalf("bind addresses: %v, %v", addrs, err)
	}
	if _, err := status.bindAddresses("0.0.0.0:8992"); err == nil {
		t.Fatal("accepted an address outside the tailnet")
	}
	p := policy{
		Accounts: map[string]accountRule{"cedar": {Principals: []string{"tailscale:birch", "tailscale:tag:dev"}}},
		Defaults: map[string]string{"tailscale:birch": "cedar", "tailscale:tag:dev": "cedar"},
	}
	for _, tc := range []struct {
		mode, address, login, forwarded, funnel, display string
		uid                                              int
	}{
		{"tailnet", "100.64.0.2:5000", "ignored", "", "", "birch", -1},
		{"tailnet", "100.64.0.3:5000", "", "", "", "tag:dev", -1},
		{"tailnet", "127.0.0.1:5000", "birch", "100.64.0.2", "", "", -1},
		{"tailnet-serve", "@", "birch", "100.64.0.2", "", "birch", os.Getuid()},
		{"tailnet-serve", "@", "birch", "100.64.0.2", "", "", os.Getuid() + 1},
		{"tailnet-serve", "@", "other", "100.64.0.2", "", "", os.Getuid()},
		{"tailnet-serve", "@", "birch", "100.64.0.2, 100.64.0.3", "", "", os.Getuid()},
		{"tailnet-serve", "@", "birch", "100.64.0.2", "?1", "", os.Getuid()},
		{"tailnet-serve", "@", "birch", "100.64.0.1", "", "", os.Getuid()},
	} {
		r := httptest.NewRequest("GET", "/api/help", nil)
		r.RemoteAddr = tc.address
		if tc.login != "" {
			r.Header.Set("Tailscale-User-Login", tc.login)
		}
		if tc.forwarded != "" {
			r.Header.Set("X-Forwarded-For", tc.forwarded)
		}
		if tc.funnel != "" {
			r.Header.Set("Tailscale-Funnel-Request", tc.funnel)
		}
		id, err := tail.identify(r, status, tc.mode, tc.uid)
		if tc.display == "" {
			if err == nil {
				t.Errorf("%+v: unexpected admission", tc)
			}
			continue
		}
		if err != nil || id.display() != tc.display {
			t.Errorf("%+v: identity = %+v, %v", tc, id, err)
			continue
		}
		if name, err := p.selectByPrincipal("", id.selectors()); err != nil || name != "cedar" ||
			!p.allowsIdentified(name, 1001, id.selectors()) {
			t.Errorf("could not select or authorize cedar for %+v: %q %v", id, name, err)
		}
	}
}
