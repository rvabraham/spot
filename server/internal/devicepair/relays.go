package devicepair

import (
	"context"
	"time"

	"tailscale.com/tailcfg"
)

const pairingRelayCount = 2

type relayPicker func(context.Context, *tailcfg.DERPMap) (tailcfg.DERPRegionID, error)

func selectPairingRelays(ctx context.Context, relays []relayEntry, previous []uint16, pick relayPicker) []relayEntry {
	active := make(map[tailcfg.DERPRegionID]relayEntry)
	for _, relay := range relays {
		if relay.State == "active" {
			active[tailcfg.DERPRegionID(relay.ID)] = relay
		}
	}
	selected := make([]relayEntry, 0, pairingRelayCount)
	for _, previousID := range previous {
		id := tailcfg.DERPRegionID(previousID)
		if relay, ok := active[id]; ok {
			selected = append(selected, relay)
			delete(active, id)
			if len(selected) == pairingRelayCount {
				return selected
			}
		}
	}
	for len(selected) < pairingRelayCount && len(active) > 0 {
		dm := &tailcfg.DERPMap{Regions: make(map[tailcfg.DERPRegionID]*tailcfg.DERPRegion, len(active))}
		for id, relay := range active {
			dm.Regions[id] = relay.region()
		}
		probe, cancel := context.WithTimeout(ctx, 10*time.Second)
		id, err := pick(probe, dm)
		cancel()
		relay, ok := active[id]
		if err != nil || !ok {
			break
		}
		selected = append(selected, relay)
		delete(active, id)
	}
	return selected
}
