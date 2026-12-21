package main

import (
	"context"
	"crypto/tls"
	"fmt"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"
	"tailscale.com/tsnet"
)

func main() {
	if len(os.Args) < 4 {
		log.Fatal("usage: peer LAB_DIR CONTROL_URL DOMAIN...")
	}
	if err := verify(os.Args[1], os.Args[2], os.Args[3:]); err != nil {
		log.Fatal(err)
	}
}

func verify(dir, controlURL string, domains []string) error {
	auth, err := os.ReadFile(filepath.Join(dir, "peer.auth"))
	if err != nil {
		return err
	}
	peerDir := filepath.Join(dir, "peer")
	if err := os.MkdirAll(peerDir, 0700); err != nil {
		return err
	}
	ts := &tsnet.Server{
		Dir: peerDir, Hostname: "acme-client", ControlURL: controlURL,
		AuthKey: strings.TrimSpace(string(auth)), Logf: func(string, ...any) {},
	}
	defer ts.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	if _, err := ts.Up(ctx); err != nil {
		return fmt.Errorf("join verifier node: %w", err)
	}
	fmt.Println("Verifier joined tailnet")
	transport := &http.Transport{TLSClientConfig: &tls.Config{MinVersion: tls.VersionTLS12}, DialContext: ts.Dial}
	defer transport.CloseIdleConnections()
	client := &http.Client{Transport: transport}
	for _, domain := range domains {
		if err := check(ctx, client, domain); err != nil {
			return fmt.Errorf("%s: %w", domain, err)
		}
		if err := checkOrigins(ctx, client, domain); err != nil {
			return fmt.Errorf("%s: %w", domain, err)
		}
	}
	return nil
}

func checkOrigins(ctx context.Context, client *http.Client, domain string) error {
	for _, tc := range []struct {
		origin string
		status int
	}{
		{"https://" + domain, http.StatusSwitchingProtocols},
		{"https://untrusted.example.test", http.StatusForbidden},
	} {
		conn, res, err := websocket.Dial(ctx, "wss://"+domain+"/api/control", &websocket.DialOptions{
			HTTPClient: client, Subprotocols: []string{"rex.control.v1"},
			HTTPHeader: http.Header{"Origin": {tc.origin}},
		})
		if conn != nil {
			conn.CloseNow()
		}
		if res == nil {
			return fmt.Errorf("origin %q: %w", tc.origin, err)
		}
		if res.StatusCode != tc.status {
			return fmt.Errorf("origin %q: HTTP %d, expected %d", tc.origin, res.StatusCode, tc.status)
		}
		fmt.Printf("%s Origin %s: HTTP %d\n", domain, tc.origin, res.StatusCode)
	}
	return nil
}

func check(ctx context.Context, client *http.Client, domain string) error {
	conn, res, err := websocket.Dial(ctx, "wss://"+domain+"/api/control", &websocket.DialOptions{
		HTTPClient: client, Subprotocols: []string{"rex.control.v1"},
	})
	if err != nil {
		return err
	}
	defer conn.CloseNow()
	if conn.Subprotocol() != "rex.control.v1" || res.TLS == nil || len(res.TLS.VerifiedChains) == 0 {
		return fmt.Errorf("missing control subprotocol or verified certificate chain")
	}
	fmt.Printf("%s HTTPS verified (issuer: %s)\n", domain, res.TLS.PeerCertificates[0].Issuer.CommonName)
	if err := wsjson.Write(ctx, conn, map[string]any{"type": "hello", "api_revision": 57}); err != nil {
		return err
	}
	var reply struct {
		Type    string
		ID      string
		Payload struct{ Tailscale struct{ State string } }
	}
	if err := wsjson.Read(ctx, conn, &reply); err != nil {
		return err
	}
	if reply.Type != "welcome" {
		return fmt.Errorf("expected welcome, got %q", reply.Type)
	}
	if err := wsjson.Write(ctx, conn, map[string]any{
		"type": "request", "id": "status", "method": "server.status", "payload": map[string]any{},
	}); err != nil {
		return err
	}
	for {
		reply.ID = ""
		if err := wsjson.Read(ctx, conn, &reply); err != nil {
			return err
		}
		if reply.ID == "status" {
			if reply.Payload.Tailscale.State != "running" {
				return fmt.Errorf("tailnet state is %q, expected running", reply.Payload.Tailscale.State)
			}
			fmt.Printf("%s WSS server.status: running\n", domain)
			return nil
		}
	}
}
