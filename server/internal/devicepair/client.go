package devicepair

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/tailscale/tailcat"
	"tailscale.com/tailcfg"
	"tailscale.com/types/key"
)

type Peer struct {
	Label   string
	address tailcat.Addr
	key     key.NodePrivate
	root    string
}

type InvalidLinkError string

var errRelaysUnreachable = errors.New("could not connect through the pairing relays")

type UnansweredPairingError struct {
	Label string
	Err   error
}

func (e *UnansweredPairingError) Error() string { return e.Err.Error() }
func (e *UnansweredPairingError) Unwrap() error { return e.Err }

func (e InvalidLinkError) Error() string {
	return "not a valid Spot pairing link: " + string(e) + ". Copy the whole link again from the server"
}

type peerFile struct {
	Label     string
	Address   tailcat.Addr    `json:",omitempty"`
	Key       key.NodePrivate `json:",omitzero"`
	Node      string          `json:",omitempty"`
	AddedFrom string          `json:",omitempty"`
	Icon      string          `json:",omitempty"`
	Endpoints []string        `json:",omitempty"`
}

type pairingFile struct {
	Address    tailcat.Addr    `json:"address"`
	DeviceKey  key.NodePrivate `json:"device_key"`
	PairedAt   time.Time       `json:"paired_at"`
	ServerName string          `json:"server_name"`
}

func pairingPath(root, node string) string {
	return filepath.Join(root, "pairings", node+".json")
}

func Join(ctx context.Context, root, link, label string, progress func(string, string) error) (Peer, error) {
	ctx, cancel := context.WithTimeout(ctx, window)
	defer cancel()
	u, err := url.Parse(link)
	if err != nil || u.Scheme != "rex" || u.Host != "pair" || u.Path != "" || u.User != nil || u.Fragment != "" {
		return Peer{}, InvalidLinkError("it doesn't start with rex://pair")
	}
	query := u.Query()
	address, token, name := tailcat.Addr(query.Get("a")), query.Get("t"), query.Get("n")
	if address == "" {
		return Peer{}, InvalidLinkError("it has no server address")
	}
	parsed, err := parseAddress(string(address))
	if err != nil {
		return Peer{}, InvalidLinkError("its server address is damaged")
	}
	tokenBytes, tokenErr := base64.RawURLEncoding.Strict().DecodeString(token)
	if tokenErr != nil || len(tokenBytes) != 16 || len(token) != 22 || !validLabel(name) {
		return Peer{}, errors.New("invalid pairing link")
	}
	if label == "" {
		label = name
	}
	if !validLabel(label) {
		return Peer{}, errors.New("invalid host label")
	}
	p := Peer{Label: label, address: address, key: key.NewNode(), root: root}
	node := parsed.info.ServerPublic.UntypedHexString()
	if old, err := Lookup(root, label); err == nil {
		oldAddress, err := parseAddress(string(old.address))
		if err != nil || oldAddress.info.ServerPublic != parsed.info.ServerPublic {
			return Peer{}, errors.New("host label already exists")
		}
		p.key = old.key
	} else if !errors.Is(err, os.ErrNotExist) {
		return Peer{}, err
	} else {
		var previous pairingFile
		if err := readPrivate(pairingPath(root, node), &previous); err == nil {
			p.key = previous.DeviceKey
		} else if !errors.Is(err, os.ErrNotExist) {
			return Peer{}, err
		}
	}
	client, closeClient := p.HTTPClient()
	defer closeClient()
	hostname, _ := os.Hostname()
	device := pairingDeviceName(hostname)
	payload, _ := json.Marshal(joinInput{Token: token, Name: device})
	first, err := exchangePair(ctx, client, http.MethodPost, payload)
	if err != nil {
		if errors.Is(err, errRelaysUnreachable) {
			return Peer{}, &UnansweredPairingError{Label: label, Err: err}
		}
		return Peer{}, err
	}
	defer func() {
		cleanup, stop := context.WithTimeout(context.WithoutCancel(ctx), 2*time.Second)
		defer stop()
		_, _ = exchangePair(cleanup, client, http.MethodDelete, nil)
	}()
	if first.State != "waiting" || len(first.Code) != 6 || strings.ContainsFunc(first.Code, func(r rune) bool { return r < '0' || r > '9' }) {
		return Peer{}, errors.New("the pairing server did not send a code")
	}
	if err := progress(label, first.Code[:3]+" "+first.Code[3:]); err != nil {
		return Peer{}, err
	}
poll:
	for {
		timer := time.NewTimer(time.Second)
		select {
		case <-ctx.Done():
			timer.Stop()
			return Peer{}, ctx.Err()
		case <-timer.C:
		}
		status, err := exchangePair(ctx, client, http.MethodGet, nil)
		if err != nil {
			return Peer{}, err
		}
		switch status.State {
		case "waiting":
		case "allowed":
			break poll
		case "refused":
			return Peer{}, errors.New("the server's owner did not allow this device")
		default:
			return Peer{}, errors.New("invalid pairing status")
		}
	}
	record := pairingFile{Address: address, DeviceKey: p.key, PairedAt: time.Now().UTC(), ServerName: name}
	if err := writeFormattedPrivate(pairingPath(root, node), &record, true); err != nil {
		return Peer{}, err
	}
	saved := peerFile{Label: label, Node: node, AddedFrom: device}
	var previous peerFile
	if readPrivate(peerPath(root, label), &previous) == nil {
		saved.Icon = previous.Icon
		saved.Endpoints = previous.Endpoints
	}
	if err := writePrivate(peerPath(root, label), &saved); err != nil {
		return Peer{}, err
	}
	return p, nil
}

func pairingDeviceName(hostname string) string {
	name, _, _ := strings.Cut(hostname, ".")
	if name == "" {
		return "spot"
	}
	return name
}

func exchangePair(ctx context.Context, client *http.Client, method string, body []byte) (joinResult, error) {
	req, err := http.NewRequestWithContext(ctx, method, "http://rex"+pairPath, bytes.NewReader(body))
	if err != nil {
		return joinResult{}, err
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := client.Do(req)
	if err != nil {
		return joinResult{}, fmt.Errorf("could not reach the pairing server: %w", err)
	}
	defer resp.Body.Close()
	if method == http.MethodDelete && resp.StatusCode >= 200 && resp.StatusCode < 300 {
		return joinResult{}, nil
	}
	if resp.StatusCode != http.StatusOK {
		return joinResult{}, fmt.Errorf("pairing server replied with HTTP %d", resp.StatusCode)
	}
	var status joinResult
	data, err := io.ReadAll(io.LimitReader(resp.Body, 4096))
	if err != nil || json.Unmarshal(data, &status) != nil {
		return joinResult{}, errors.New("invalid pairing response")
	}
	return status, nil
}

func validLabel(label string) bool {
	return label != "" && strings.TrimSpace(label) == label && len(label) <= 255 &&
		!strings.ContainsAny(label, ":/\\") && !strings.ContainsFunc(label, unicode.IsControl)
}

func peerPath(root, label string) string {
	hash := sha256.Sum256([]byte(strings.ToLower(label)))
	return filepath.Join(root, "pairing", "hosts", hex.EncodeToString(hash[:])+".json")
}

func Lookup(root, label string) (Peer, error) {
	if !validLabel(label) {
		return Peer{}, os.ErrNotExist
	}
	var saved peerFile
	if err := readPrivate(peerPath(root, label), &saved); err != nil {
		return Peer{}, err
	}
	if saved.Node != "" {
		node, err := hex.DecodeString(saved.Node)
		if err != nil || len(node) != key.NodePublicRawLen {
			return Peer{}, errors.New("invalid paired server key")
		}
		var record pairingFile
		if err := readPrivate(pairingPath(root, saved.Node), &record); err != nil {
			return Peer{}, err
		}
		address, err := parseAddress(string(record.Address))
		if err != nil || address.info.ServerPublic.UntypedHexString() != saved.Node || record.DeviceKey.IsZero() {
			return Peer{}, errors.New("invalid paired server record")
		}
		return Peer{Label: saved.Label, address: record.Address, key: record.DeviceKey, root: root}, nil
	}
	return Peer{Label: saved.Label, address: saved.Address, key: saved.Key, root: root}, nil
}

func (p Peer) HTTPClient() (*http.Client, func()) {
	lifetime, cancelLifetime := context.WithCancel(context.Background())
	var mu sync.Mutex
	var client *tailcat.Client
	var closed bool
	transport := &http.Transport{
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
			defer cancel()
			stop := context.AfterFunc(lifetime, cancel)
			defer stop()
			mu.Lock()
			if closed {
				mu.Unlock()
				return nil, net.ErrClosed
			}
			if client != nil {
				tc := client
				mu.Unlock()
				return tc.DialTCPPort(ctx, 80)
			}
			defer mu.Unlock()
			addresses, err := p.transportAddresses(ctx)
			if err != nil {
				return nil, err
			}
			for _, addr := range addresses {
				tc := &tailcat.Client{Server: addr, Key: p.key, Logf: func(string, ...any) {}}
				attempt, cancel := context.WithTimeout(ctx, 8*time.Second)
				conn, err := tc.DialTCPPort(attempt, 80)
				cancel()
				if err == nil {
					client = tc
					return conn, nil
				}
				_ = tc.Close()
				if ctx.Err() != nil {
					return nil, ctx.Err()
				}
			}
			return nil, errRelaysUnreachable
		},
	}
	return &http.Client{
			Transport:     transport,
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		}, func() {
			cancelLifetime()
			transport.CloseIdleConnections()
			mu.Lock()
			defer mu.Unlock()
			closed = true
			if client != nil {
				_ = client.Close()
			}
		}
}

func (p Peer) transportAddresses(ctx context.Context) ([]tailcat.Addr, error) {
	address := p.address
	if strings.HasPrefix(string(address), "tc") {
		return []tailcat.Addr{address}, nil
	}
	a, err := parseAddress(string(address))
	if err != nil {
		return nil, err
	}
	req, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	dir := ""
	if p.root != "" {
		dir = filepath.Join(p.root, "relay-list")
	}
	relays, err := fetchRelays(req, dir)
	if err != nil {
		return nil, err
	}
	var addresses []tailcat.Addr
	for _, id := range a.relays {
		for _, relay := range relays {
			if relay.ID == id {
				info := a.info
				info.Region = []*tailcfg.DERPRegion{relay.region()}
				addresses = append(addresses, info.Addr())
				break
			}
		}
	}
	if len(addresses) == 0 {
		return nil, errors.New("none of the advertised pairing relays are available")
	}
	return addresses, nil
}
