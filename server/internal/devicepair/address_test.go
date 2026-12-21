package devicepair

import (
	"encoding/base64"
	"slices"
	"testing"

	"github.com/tailscale/tailcat"
	"tailscale.com/types/key"
)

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
	for _, raw := range [][]byte{data[:108], append([]byte{2}, data[1:]...), append(slices.Clone(data), 4, 2, 0, 1)} {
		if _, err := parseAddress("rx" + base64.RawURLEncoding.EncodeToString(raw)); err == nil {
			t.Fatal("accepted malformed address")
		}
	}
}
