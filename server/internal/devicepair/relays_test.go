package devicepair

import (
	"context"
	"slices"
	"testing"

	"tailscale.com/tailcfg"
)

func TestSelectPairingRelays(t *testing.T) {
	relays := []relayEntry{
		{ID: 1002, State: "active"},
		{ID: 1010, State: "active"},
		{ID: 1013, State: "active"},
		{ID: 901, State: "closing"},
	}
	for _, tc := range []struct {
		name       string
		prior      []uint16
		preference []tailcfg.DERPRegionID
		want       []uint16
	}{
		{"fresh", nil, []tailcfg.DERPRegionID{1010, 1002, 1013}, []uint16{1010, 1002}},
		{"retained", []uint16{1002, 1013}, nil, []uint16{1002, 1013}},
		{"replace closing", []uint16{901, 1002}, []tailcfg.DERPRegionID{1002, 1010}, []uint16{1002, 1010}},
		{"only one reachable", nil, []tailcfg.DERPRegionID{1010}, []uint16{1010}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			pick := func(_ context.Context, dm *tailcfg.DERPMap) (tailcfg.DERPRegionID, error) {
				if dm.Regions[901] != nil {
					t.Fatal("closing region was offered for selection")
				}
				for _, id := range tc.preference {
					if dm.Regions[id] != nil {
						return id, nil
					}
				}
				return 0, nil
			}
			var ids []uint16
			for _, relay := range selectPairingRelays(t.Context(), relays, tc.prior, pick) {
				ids = append(ids, relay.ID)
			}
			if !slices.Equal(ids, tc.want) {
				t.Fatalf("selected %v, want %v", ids, tc.want)
			}
		})
	}
}
