package server

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
)

type pairingFixture struct {
	PairingController
	name string
}

func (p *pairingFixture) PairingOpen(_ context.Context, name string) (ServerPairingOpenOutput, error) {
	p.name = name
	return ServerPairingOpenOutput{Link: "fixture-link", Pairing: p.PairingStatus()}, nil
}

func (p *pairingFixture) PairingStatus() ServerPairingStatus {
	return ServerPairingStatus{State: "on"}
}

type tailscaleFixture struct{ TailscaleController }

func (*tailscaleFixture) SetTailscaleStatusListener(func(ServerTailscaleStatus)) {}
func (*tailscaleFixture) TailscaleStatus() ServerTailscaleStatus {
	return ServerTailscaleStatus{State: "starting"}
}
func (t *tailscaleFixture) TailscaleEnable(_ context.Context, in ServerTailscaleEnableInput) (ServerTailscaleStatus, error) {
	status := t.TailscaleStatus()
	status.AllowTailnetMembers = in.AllowTailnetMembers
	return status, nil
}

func TestLocalControllerRoutes(t *testing.T) {
	ctx := context.Background()
	s := NewConfig(Config{})
	defer s.Close()
	req := Request{Method: "server.pairing.open", Payload: json.RawMessage(`{"name":"studio"}`)}
	if _, err := s.ServeAPI(ctx, req); err == nil || !strings.Contains(err.Error(), "forbidden") {
		t.Fatalf("remote open error: %v", err)
	}
	req.Local = true
	if _, err := s.ServeAPI(ctx, req); err == nil || !strings.Contains(err.Error(), "not_supported") {
		t.Fatalf("unconfigured open error: %v", err)
	}
	p := &pairingFixture{}
	s.SetPairingController(p)
	if out, err := s.ServeAPI(ctx, req); err != nil || out.(ServerPairingOpenOutput).Link != "fixture-link" || p.name != "studio" {
		t.Fatalf("pairing open: %+v, %v; name=%q", out, err, p.name)
	}
	s.SetTailscaleController(&tailscaleFixture{})
	req = Request{Method: "server.tailscale.enable", Local: true, Payload: json.RawMessage(`{"allow_tailnet_members":true}`)}
	if out, err := s.ServeAPI(ctx, req); err != nil || !out.(ServerTailscaleEnableOutput).Tailscale.AllowTailnetMembers {
		t.Fatalf("tailscale enable: %+v, %v", out, err)
	}
	out, err := s.ServeAPI(ctx, Request{Method: "server.status"})
	if err != nil {
		t.Fatal(err)
	}
	status := out.(ServerStatusOutput)
	if status.Pairing == nil || status.Pairing.State != "on" || status.Tailscale == nil || status.Tailscale.State != "starting" {
		t.Fatalf("status: %+v", status)
	}
}
