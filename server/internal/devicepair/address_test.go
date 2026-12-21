package devicepair

import (
	"encoding/base64"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/tailscale/tailcat"
	"tailscale.com/types/key"
)

func TestPairingDeviceName(t *testing.T) {
	for host, want := range map[string]string{"laptop.example.com": "laptop", "laptop": "laptop", "": "spot"} {
		if got := pairingDeviceName(host); got != want {
			t.Errorf("pairingDeviceName(%q) = %q, want %q", host, got, want)
		}
	}
}

func TestRelayCacheRead(t *testing.T) {
	dir := t.TempDir()
	valid := relayEntry{ID: 1002, Name: "fixture", Host: "relay.example", State: "active"}
	cache := relayCache{URL: relayListURL, FetchedAt: time.Now().UTC(),
		List: relayList{MaxAgeSeconds: 60, Relays: []relayEntry{valid, {ID: 0, Host: "ignored.example"}}}}
	raw, err := json.Marshal(cache)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "relay-list.json"), raw, 0644); err != nil {
		t.Fatal(err)
	}
	got, err := fetchRelays(t.Context(), dir)
	if err != nil || !slices.Equal(got, []relayEntry{valid}) {
		t.Fatalf("relays: %v (%v)", got, err)
	}
}

func TestInvitationLinkEscapesName(t *testing.T) {
	if got := invitationLink("rxaddress", "Lab + Name", "token"); got != "rex://pair?a=rxaddress&n=Lab%20%2B%20Name&t=token" {
		t.Fatalf("link: %s", got)
	}
}

func TestPairingAddress(t *testing.T) {
	keys := tailcat.NewPrivateKey()
	a := pairAddress{info: keys.Public, relays: []uint16{1010, 1002}}
	a.info.ServerDiscoPublic = tailcat.DiscoPublic{DiscoPublic: key.NewDisco().Public()}
	encoded := a.encode()
	data, err := base64.RawURLEncoding.DecodeString(encoded[2:])
	if err != nil || len(data) != 109 || !slices.Equal(data[103:], []byte{4, 4, 3, 242, 3, 234}) {
		t.Fatal("incorrect v1 TLV structure")
	}
	got, err := parseAddress(encoded)
	if err != nil || got.encode() != encoded {
		t.Fatal("address did not round-trip")
	}
	reordered := append([]byte{1, 80, 1, 7}, data[103:]...)
	reordered = append(reordered, 80, 1, 9)
	reordered = append(reordered, data[1:103]...)
	got, err = parseAddress("rx" + base64.RawURLEncoding.EncodeToString(reordered))
	if err != nil || got.encode() != encoded {
		t.Fatal("address with reordered fields and unknown fields did not round-trip")
	}
	for _, raw := range [][]byte{data[:108], append([]byte{2}, data[1:]...), append(slices.Clone(data), 4, 2, 0, 1)} {
		if _, err := parseAddress("rx" + base64.RawURLEncoding.EncodeToString(raw)); err == nil {
			t.Fatal("accepted malformed address")
		}
	}
}
