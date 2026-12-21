package devicepair

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"unicode"

	"github.com/tailscale/tailcat"
	"tailscale.com/types/key"
)

type Peer struct {
	Label   string
	address tailcat.Addr
	key     key.NodePrivate
}

type peerFile struct {
	Label     string
	Address   tailcat.Addr
	Key       key.NodePrivate
	Icon      string   `json:",omitempty"`
	Endpoints []string `json:",omitempty"`
}

func Join(ctx context.Context, root, link, label string, progress func(string, string) error) (Peer, error) {
	ctx, cancel := context.WithTimeout(ctx, window)
	defer cancel()
	u, err := url.Parse(link)
	if err != nil || u.Scheme != "spot" || u.Host != "pair" || u.Path != "" || u.User != nil || u.Fragment != "" {
		return Peer{}, errors.New("invalid Spot pairing link")
	}
	query := u.Query()
	address, token, name := tailcat.Addr(query.Get("a")), query.Get("t"), query.Get("n")
	info, err := tailcat.ParseAddr(address)
	if err != nil || info.PresharedKey.IsZero() || len(token) != 48 || !validLabel(name) {
		return Peer{}, errors.New("invalid Spot pairing link")
	}
	if label == "" {
		label = name
	}
	if !validLabel(label) {
		return Peer{}, errors.New("invalid host label")
	}
	p := Peer{Label: label, address: address, key: key.NewNode()}
	if old, err := Lookup(root, label); err == nil {
		if old.address != address {
			return Peer{}, errors.New("host label already exists")
		}
		p.key = old.key
	} else if !errors.Is(err, os.ErrNotExist) {
		return Peer{}, err
	}
	client, closeClient := p.HTTPClient()
	defer closeClient()
	device, _ := os.Hostname()
	if device == "" {
		device = "spot"
	}
	payload, _ := json.Marshal(joinInput{Token: token, Name: device})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, "http://paired"+pairPath, bytes.NewReader(payload))
	if err != nil {
		return Peer{}, err
	}
	resp, err := client.Do(req)
	if err != nil {
		return Peer{}, errors.New("could not reach the pairing server")
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		return Peer{}, errors.New(strings.TrimSpace(string(body)))
	}
	results := json.NewDecoder(io.LimitReader(resp.Body, 4096))
	var first, last joinResult
	if err := results.Decode(&first); err != nil || first.Code == "" {
		return Peer{}, errors.New("the pairing server did not send a code")
	}
	if err := progress(label, first.Code); err != nil {
		return Peer{}, err
	}
	if err := results.Decode(&last); err != nil || last.Accepted == nil {
		return Peer{}, errors.New("the device was not accepted")
	}
	if !*last.Accepted {
		return Peer{}, errors.New("the server's owner did not allow this device")
	}
	saved := peerFile{Label: label, Address: address, Key: p.key}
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
	return Peer{Label: saved.Label, address: saved.Address, key: saved.Key}, nil
}

func (p Peer) HTTPClient() (*http.Client, func()) {
	client := &tailcat.Client{Server: p.address, Key: p.key, Logf: func(string, ...any) {}}
	transport := &http.Transport{
		DisableKeepAlives: true,
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			return client.DialTCPPort(ctx, 80)
		},
	}
	return &http.Client{
			Transport:     transport,
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		}, func() {
			transport.CloseIdleConnections()
			_ = client.Close()
		}
}
