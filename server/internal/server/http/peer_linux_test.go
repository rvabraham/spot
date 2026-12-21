package http

import (
	"net"
	"path/filepath"
	"testing"
)

func TestUnixPeerPrincipalRemoteAddr(t *testing.T) {
	socket := filepath.Join(t.TempDir(), "peer.sock")
	listener, err := net.Listen("unix", socket)
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	client, err := net.Dial("unix", socket)
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	conn, err := listener.Accept()
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	got := principalFor(SetPeerPrincipal(t.Context(), conn))
	if got.Kind != "peer" || got.RemoteAddr != "@" {
		t.Fatalf("peer principal: %+v", got)
	}
}
