package devicepair

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"tailscale.com/types/key"
)

func TestPairedHostLifecycle(t *testing.T) {
	root := t.TempDir()
	saved := peerFile{Label: "Studio", Key: key.NewNode()}
	if err := writePrivate(peerPath(root, saved.Label), &saved); err != nil {
		t.Fatal(err)
	}
	hosts, err := ListHosts(root)
	if err != nil || len(hosts) != 1 || hosts[0].Label != "Studio" {
		t.Fatalf("hosts: %v, %v", hosts, err)
	}
	icon := "star"
	addresses := []string{"https://demo.example", hosts[0].Endpoint()}
	if err := EditHost(root, "studio", "Lab", &icon, addresses); err != nil {
		t.Fatal(err)
	}
	if _, err := Lookup(root, "Studio"); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("old label: %v", err)
	}
	if peer, err := LookupEndpoint(root, hosts[0].Endpoint()); err != nil || peer.Label != "Lab" || peer.key.Public() != saved.Key.Public() {
		t.Fatalf("lookup after rename: %v, %v", peer.Label, err)
	}
	if all, err := ListHosts(root); err != nil || len(all) != 1 || all[0].Icon != icon || !slices.Equal(all[0].Endpoints, addresses) {
		t.Fatalf("hosts after edit: %v, %v", all, err)
	}
	if err := RemoveHost(root, "lab"); err != nil {
		t.Fatal(err)
	}
	if _, err := LookupEndpoint(root, hosts[0].Endpoint()); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("removed endpoint: %v", err)
	}
}

func TestPairingConfirmationAndRevocation(t *testing.T) {
	var denied atomic.Bool
	root := t.TempDir()
	allowed := func() error {
		if denied.Load() {
			return errors.New("pairing denied")
		}
		return nil
	}
	c, err := New(t.Context(), root, nil, allowed)
	if err != nil {
		t.Fatal(err)
	}
	c.invite, c.until = "test-invitation", time.Now().Add(time.Minute)
	peer := key.NewNode().Public()
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { c.join(w, r, peer) }))
	defer s.Close()
	ctx, cancel := context.WithTimeout(t.Context(), time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, s.URL, strings.NewReader(`{"Token":"test-invitation","Name":"studio"}`))
	if err != nil {
		t.Fatal(err)
	}
	res, err := s.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	decoder := json.NewDecoder(res.Body)
	var first, last joinResult
	if err := decoder.Decode(&first); err != nil {
		t.Fatal(err)
	}
	status := c.PairingStatus()
	if first.Code != status.Request.Code || len(strings.ReplaceAll(first.Code, " ", "")) != 6 {
		t.Fatal("pairing codes did not match")
	}
	if _, err := c.PairingConfirm(ctx, "incorrect"); err == nil {
		t.Fatal("wrong code accepted")
	}
	denied.Store(true)
	if _, err := c.PairingConfirm(ctx, first.Code); err == nil {
		t.Fatal("policy did not block the approval")
	}
	denied.Store(false)
	if _, err := c.PairingConfirm(ctx, strings.ReplaceAll(first.Code, " ", "")); err != nil {
		t.Fatal(err)
	}
	if err := decoder.Decode(&last); err != nil || last.Accepted == nil || !*last.Accepted {
		t.Fatalf("approval not sent: %v", err)
	}
	info, err := os.Stat(filepath.Join(root, "pairing", "server.json"))
	if err != nil || info.Mode().Perm() != 0600 {
		t.Fatalf("private state is missing or has the wrong mode: %v", err)
	}
	c, err = New(t.Context(), root, nil, allowed)
	if err != nil {
		t.Fatal(err)
	}
	if got := c.PairingStatus(); !got.OpenUntil.IsZero() || len(got.Devices) != 1 {
		t.Fatalf("unexpected persisted state: %+v", got)
	}
	got, err := c.PairingRemove(ctx, "studio")
	if err != nil || len(got.Devices) != 0 {
		t.Fatalf("remove: %+v, %v", got, err)
	}
}

func TestPairingCloseReportsPreviousState(t *testing.T) {
	c, err := New(t.Context(), t.TempDir(), nil, func() error { return nil })
	if err != nil {
		t.Fatal(err)
	}
	c.invite, c.until = "test-invitation", time.Now().Add(time.Minute)
	closed, err := c.PairingClose(t.Context())
	if err != nil || closed.State != "on" || !closed.OpenUntil.IsZero() {
		t.Fatalf("close returned %+v, %v", closed, err)
	}
	if status := c.PairingStatus(); status.State != "off" || !status.OpenUntil.IsZero() {
		t.Fatalf("closed pairing status: %+v", status)
	}
}
