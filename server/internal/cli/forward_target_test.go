package cli

import (
	"net/netip"
	"strings"
	"testing"
)

func TestParseForwardTarget(t *testing.T) {
	for _, tt := range []struct {
		input, host, rewritten string
		port                   uint16
	}{
		{"8080", "localhost", "http://[::1]:9010", 8080},
		{"[2001:db8::1]:5432", "2001:db8::1", "http://[::1]:9010", 5432},
		{"postgres://user@db/app?q=1#section", "db", "postgres://user@[::1]:9010/app?q=1#section", 5432},
	} {
		target, err := parseForwardTarget(tt.input)
		if err != nil {
			t.Fatalf("%s: %v", tt.input, err)
		}
		if target.host != tt.host || target.port != tt.port || target.at("::1", 9010) != tt.rewritten {
			t.Fatalf("%s: %+v, rewritten %s", tt.input, target, target.at("::1", 9010))
		}
	}
	for _, tt := range []struct{ input, diagnostic string }{
		{"server", "want a URL, host:port or port"},
		{"db:0", "1 to 65535"},
		{"custom://db/app", "give a port"},
	} {
		if _, err := parseForwardTarget(tt.input); err == nil || !strings.Contains(err.Error(), tt.diagnostic) {
			t.Fatalf("%s: got %v, want %q", tt.input, err, tt.diagnostic)
		}
	}
}

type forwardTestAddrs []string

func (a forwardTestAddrs) Addrs() []string { return a }

func TestForwardListenAddress(t *testing.T) {
	bind, err := parseForwardBind("*")
	if err != nil || !bind.IsUnspecified() || localForwardHost(bind) != "localhost" {
		t.Fatalf("wildcard: %v, %v", bind, err)
	}
	target := endpoint{server: "https://server.example:9000"}
	if got := serverForwardHost(bind, &target); got != "server.example" {
		t.Fatal(got)
	}
	if got := serverForwardHost(netip.MustParseAddr("::1"), &target); got != "::1" {
		t.Fatal(got)
	}
	if _, err := parseForwardBind("fe80::1%en0"); err == nil {
		t.Fatal("accepted a scoped bind address")
	}
	if port, err := forwardPort(forwardTestAddrs{"[::1]:8090"}); err != nil || port != 8090 {
		t.Fatalf("forward port: %d, %v", port, err)
	}
	if _, err := forwardPort(forwardTestAddrs{"/run/test.sock"}); err == nil {
		t.Fatal("accepted a Unix socket as a TCP forward")
	}
}
