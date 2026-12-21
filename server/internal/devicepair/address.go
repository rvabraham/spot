package devicepair

import (
	"context"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/tailscale/tailcat"
	"tailscale.com/tailcfg"
	"tailscale.com/util/dnsname"
)

const relayListURL = "https://relays.superlogical.com/v1/relays.json"

var errAddress = errors.New("invalid pairing address")

type pairAddress struct {
	info   tailcat.ConnInfo
	relays []uint16
}

func (a pairAddress) encode() string {
	node, _ := a.info.ServerPublic.MarshalBinary()
	disco, _ := a.info.ServerDiscoPublic.MarshalBinary()
	psk, _ := a.info.PresharedKey.MarshalBinary()
	raw := []byte{1}
	for i, value := range [][]byte{node, disco, psk} {
		raw = append(raw, byte(i+1), byte(len(value)))
		raw = append(raw, value...)
	}
	raw = append(raw, 4, byte(2*len(a.relays)))
	for _, relay := range a.relays {
		raw = binary.BigEndian.AppendUint16(raw, relay)
	}
	return "rx" + base64.RawURLEncoding.EncodeToString(raw)
}

func parseAddress(address string) (pairAddress, error) {
	var result pairAddress
	encoded, ok := strings.CutPrefix(address, "rx")
	if !ok || len(encoded) > 1024 {
		return result, errAddress
	}
	raw, err := base64.RawURLEncoding.Strict().DecodeString(encoded)
	if err != nil || len(raw) == 0 || raw[0] != 1 {
		return result, errAddress
	}
	var seen [5]bool
	for raw = raw[1:]; len(raw) > 0; {
		if len(raw) < 2 || int(raw[1]) > len(raw)-2 {
			return result, errAddress
		}
		tag, n := raw[0], int(raw[1])
		value := raw[2 : 2+n]
		raw = raw[2+n:]
		if tag >= 1 && tag <= 4 {
			if seen[tag] {
				return result, errAddress
			}
			seen[tag] = true
		}
		switch tag {
		case 1:
			err = result.info.ServerPublic.UnmarshalBinary(value)
		case 2:
			err = result.info.ServerDiscoPublic.UnmarshalBinary(value)
		case 3:
			err = result.info.PresharedKey.UnmarshalBinary(value)
		case 4:
			if n == 0 || n%2 != 0 {
				return result, errAddress
			}
			for len(value) != 0 {
				id := binary.BigEndian.Uint16(value)
				if id == 0 {
					return result, errAddress
				}
				result.relays = append(result.relays, id)
				value = value[2:]
			}
		}
		if err != nil {
			return result, errAddress
		}
	}
	if result.info.ServerPublic.IsZero() || result.info.ServerDiscoPublic.IsZero() || result.info.PresharedKey.IsZero() || len(result.relays) == 0 {
		return result, errAddress
	}
	return result, nil
}

type relayEntry struct {
	ID    uint16 `json:"id"`
	Name  string `json:"name"`
	Host  string `json:"host"`
	State string `json:"state"`
}

func (e relayEntry) region() *tailcfg.DERPRegion {
	id := tailcfg.DERPRegionID(e.ID)
	return &tailcfg.DERPRegion{RegionID: id, RegionName: e.Name, RegionCode: "pair", Nodes: []*tailcfg.DERPNode{
		{Name: e.Host, RegionID: id, HostName: e.Host},
	}}
}

type relayList struct {
	MaxAgeSeconds int          `json:"max_age_seconds"`
	Message       string       `json:"message"`
	Relays        []relayEntry `json:"relays"`
}

type relayCache struct {
	URL       string    `json:"url"`
	ETag      string    `json:"etag"`
	FetchedAt time.Time `json:"fetched_at"`
	List      relayList `json:"list"`
}

func fetchRelays(ctx context.Context, dir string) ([]relayEntry, error) {
	path := filepath.Join(dir, "relay-list.json")
	var cache relayCache
	if dir != "" {
		if f, err := os.Open(path); err == nil {
			if json.NewDecoder(io.LimitReader(f, 1<<20)).Decode(&cache) != nil || cache.URL != relayListURL {
				cache = relayCache{}
			}
			_ = f.Close()
		}
	}
	now := time.Now().UTC()
	if cache.List.MaxAgeSeconds > 0 && !cache.FetchedAt.After(now) &&
		now.Sub(cache.FetchedAt).Seconds() < float64(cache.List.MaxAgeSeconds) {
		return validRelays(cache.List.Relays), nil
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, relayListURL, nil)
	if err != nil {
		return nil, err
	}
	if cache.ETag != "" {
		req.Header.Set("If-None-Match", cache.ETag)
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil, errors.New("could not fetch the pairing relay list")
	}
	defer res.Body.Close()
	switch res.StatusCode {
	case http.StatusOK:
		var reply relayList
		if json.NewDecoder(io.LimitReader(res.Body, 1<<20)).Decode(&reply) != nil || len(validRelays(reply.Relays)) == 0 {
			return nil, errors.New("invalid pairing relay list")
		}
		cache = relayCache{URL: relayListURL, ETag: res.Header.Get("ETag"), List: reply}
	case http.StatusNotModified:
		if len(cache.List.Relays) == 0 {
			return nil, errors.New("invalid pairing relay list")
		}
	default:
		return nil, errors.New("invalid pairing relay list")
	}
	cache.FetchedAt = now
	if dir != "" {
		_ = writePairingState(path, 0644, func(f *os.File) error {
			raw, err := json.Marshal(cache)
			if err == nil {
				_, err = f.Write(raw)
			}
			return err
		})
	}
	return validRelays(cache.List.Relays), nil
}

func validRelays(relays []relayEntry) []relayEntry {
	valid := make([]relayEntry, 0, len(relays))
	for _, relay := range relays {
		if relay.ID != 0 && relay.Host != "" && dnsname.ValidHostname(relay.Host) == nil {
			valid = append(valid, relay)
		}
	}
	return valid
}

func invitationLink(address, name, token string) string {
	query := url.Values{"a": {address}, "n": {name}, "t": {token}}.Encode()
	u := url.URL{Scheme: "rex", Host: "pair", RawQuery: strings.ReplaceAll(query, "+", "%20")}
	return u.String()
}
