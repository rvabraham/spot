package tailnet

import (
	"context"
	"errors"
	"log/slog"
	"strings"
	"testing"

	"github.com/rvabraham/spot/server/internal/server"
	"tailscale.com/ipn/ipnstate"
	"tailscale.com/tailcfg"
)

func TestDisabledAndPolicy(t *testing.T) {
	c := New(t.TempDir(), server.ServerTailscaleEnableInput{}, nil, slog.Default(), func() error { return errors.New("policy denied") })
	ctx := context.Background()
	for _, run := range []func(context.Context) (server.ServerTailscaleStatus, error){c.TailscaleDisable, c.TailscaleLogout} {
		if got, err := run(ctx); err != nil || got.State != "disabled" {
			t.Fatalf("got %+v, %v", got, err)
		}
	}
	_, err := c.TailscaleLogin(ctx)
	var typed *server.TailscaleError
	if !errors.As(err, &typed) || typed.Code != "conflict" {
		t.Fatalf("login: %v", err)
	}
	_, err = c.TailscaleEnable(ctx, server.ServerTailscaleEnableInput{})
	if !errors.As(err, &typed) || typed.Code != "forbidden" {
		t.Fatalf("enable: %v", err)
	}
}

func TestStateAndAdmission(t *testing.T) {
	root := t.TempDir()
	if dir := stateDir(root, "http://127.0.0.1:18644"); !strings.HasSuffix(dir, "/tsnet/node-c67215e283eb7b86") {
		t.Fatal(dir)
	}
	state := projectStatus(&ipnstate.Status{BackendState: "NeedsMachineAuth"}, server.ServerTailscaleEnableInput{})
	if state.State != "needs_machine_approval" || state.HTTPS.State != "pending" {
		t.Fatalf("%+v", state)
	}
	state = projectStatus(&ipnstate.Status{BackendState: "Running", Self: &ipnstate.PeerStatus{DNSName: "host.test.", UserID: 42}, User: map[tailcfg.UserID]tailcfg.UserProfile{42: {LoginName: "owner"}}}, server.ServerTailscaleEnableInput{AllowTailnetMembers: true})
	if state.State != "running" || state.DNSName != "host.test" || state.Account.LoginName != "owner" || !state.AllowTailnetMembers {
		t.Fatalf("%+v", state)
	}
	if !admitPeer(42, 42, false, false) || admitPeer(42, 43, false, false) || admitPeer(42, 42, true, false) || !admitPeer(42, 43, true, true) || admitPeer(0, 0, false, false) {
		t.Fatal("incorrect owner/member admission")
	}
}
