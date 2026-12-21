package devicepair

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"math/big"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/rvabraham/spot/server/internal/server"
	"github.com/tailscale/tailcat"
	"tailscale.com/types/key"
)

const (
	window   = 5 * time.Minute
	pairPath = "/pair"
)

type Device struct {
	Key    key.NodePublic
	Status server.ServerPairingDevice
}

type State struct {
	Key      key.NodePrivate
	PSK      tailcat.PresharedKey
	RelayID  uint16
	RelayIDs []uint16
	Devices  []Device
}

type request struct {
	status server.ServerPairingRequest
	peer   key.NodePublic
}

type decision struct {
	result string
	until  time.Time
}

type Controller struct {
	mu           sync.Mutex
	dir          string
	ctx          context.Context
	allowed      func() error
	handler      http.Handler
	state        State
	transports   []*tailcat.Server
	http         *http.Server
	cancel       context.CancelFunc
	connections  map[key.NodePublic]map[net.Conn]struct{}
	invite, name string
	until        time.Time
	pending      *request
	decisions    map[key.NodePublic]decision
}

func New(ctx context.Context, root, endpoint string, handler http.Handler, allowed func() error) (*Controller, error) {
	dir := serverPairingDir(root, endpoint)
	state, err := loadServerPairing(root, dir)
	if err != nil {
		return nil, err
	}
	c := &Controller{
		dir: dir, state: state, ctx: ctx, handler: handler, allowed: allowed,
		connections: make(map[key.NodePublic]map[net.Conn]struct{}),
		decisions:   make(map[key.NodePublic]decision),
	}
	return c, nil
}

func (c *Controller) Run() {
	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()
	defer func() {
		c.mu.Lock()
		c.stopLocked()
		c.mu.Unlock()
	}()
	for c.ctx.Err() == nil {
		c.mu.Lock()
		c.expireLocked()
		if c.allowed() != nil || c.invite == "" && len(c.state.Devices) == 0 && len(c.decisions) == 0 {
			c.stopLocked()
		} else if len(c.transports) == 0 {
			_ = c.startLocked()
		}
		c.mu.Unlock()
		select {
		case <-c.ctx.Done():
		case <-ticker.C:
		}
	}
}

func (c *Controller) startLocked() error {
	if len(c.transports) != 0 {
		return nil
	}
	if c.state.Key.IsZero() {
		keys := tailcat.NewPrivateKey()
		c.state.Key, c.state.PSK = keys.Private, keys.Public.PresharedKey
	}
	ctx, cancel := context.WithCancel(c.ctx)
	start, stop := context.WithTimeout(ctx, 25*time.Second)
	defer stop()
	relays, err := fetchRelays(start, c.dir)
	if err != nil {
		cancel()
		return err
	}
	selected := selectPairingRelays(start, relays, c.state.RelayIDs, tailcat.PickBestRegion)
	if len(selected) == 0 {
		cancel()
		return errors.New("no reachable active pairing relay")
	}
	var transports []*tailcat.Server
	var ids []uint16
	srv := &http.Server{
		BaseContext: func(ln net.Listener) context.Context {
			return context.WithValue(ctx, transportKey{}, ln.(pairingListener).transport)
		},
		ReadHeaderTimeout: 5 * time.Second,
		ConnContext: func(ctx context.Context, conn net.Conn) context.Context {
			return context.WithValue(ctx, connectionKey{}, conn)
		},
	}
	var listeners []net.Listener
	cleanup := func() {
		cancel()
		for i, tc := range transports {
			_ = listeners[i].Close()
			_ = tc.Close()
		}
	}
	for _, relay := range selected {
		tc := &tailcat.Server{
			Key: c.state.Key, PresharedKey: c.state.PSK, Region: relay.region(),
			Logf: func(string, ...any) {},
			AllowClient: func(peer key.NodePublic) bool {
				c.mu.Lock()
				defer c.mu.Unlock()
				d, decided := c.decisions[peer]
				return ctx.Err() == nil && c.allowed() == nil && (c.deviceLocked(peer) >= 0 ||
					(c.invite != "" && time.Now().Before(c.until)) || (decided && time.Now().Before(d.until)))
			},
		}
		ln, err := tc.Listen(start, "tcp", ":80")
		if err != nil {
			_ = tc.Close()
			cleanup()
			return errors.New("could not start the pairing transport")
		}
		transports = append(transports, tc)
		listeners = append(listeners, ln)
		ids = append(ids, relay.ID)
	}
	if err := writeFormattedPrivate(filepath.Join(c.dir, "tunnel.json"), tunnelFile{
		Key: c.state.Key, PSK: c.state.PSK, Relays: ids,
	}, true); err != nil {
		cleanup()
		return err
	}
	srv.Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		tc, _ := r.Context().Value(transportKey{}).(*tailcat.Server)
		if tc == nil {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		c.serve(tc, w, r)
	})
	c.state.RelayIDs = ids
	c.transports, c.http, c.cancel = transports, srv, cancel
	for i, ln := range listeners {
		go srv.Serve(pairingListener{Listener: ln, transport: transports[i]})
	}
	return nil
}

type pairingListener struct {
	net.Listener
	transport *tailcat.Server
}

func (c *Controller) stopLocked() {
	c.closeInvitationLocked()
	clear(c.decisions)
	if len(c.transports) == 0 {
		return
	}
	c.cancel()
	for _, conns := range c.connections {
		for conn := range conns {
			_ = conn.Close()
		}
	}
	clear(c.connections)
	srv, transports := c.http, c.transports
	c.transports, c.http, c.cancel = nil, nil, nil
	go func() {
		_ = srv.Close()
		for _, tc := range transports {
			_ = tc.Close()
		}
	}()
}

func (c *Controller) expireLocked() {
	now := time.Now()
	if c.invite != "" && !now.Before(c.until) {
		c.closeInvitationLocked()
	}
	for peer, d := range c.decisions {
		if !now.Before(d.until) {
			delete(c.decisions, peer)
		}
	}
}

func (c *Controller) closeInvitationLocked() {
	c.invite, c.name, c.until = "", "", time.Time{}
	if c.pending != nil {
		c.recordDecisionLocked(c.pending.peer, "refused")
		c.pending = nil
	}
}

func (c *Controller) statusLocked() server.ServerPairingStatus {
	status := server.ServerPairingStatus{State: "off"}
	if c.invite != "" || len(c.state.Devices) > 0 {
		status.State = "on"
	}
	status.OpenUntil = c.until
	if c.pending != nil {
		status.Request = c.pending.status
	}
	for _, device := range c.state.Devices {
		s := device.Status
		s.Connected = len(c.connections[device.Key]) != 0
		status.Devices = append(status.Devices, s)
	}
	return status
}

func (c *Controller) PairingStatus() server.ServerPairingStatus {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.expireLocked()
	status := c.statusLocked()
	if err := c.allowed(); err != nil {
		status.State, status.Error = "off", err.Error()
		status.Request = server.ServerPairingRequest{}
		status.OpenUntil = time.Time{}
	}
	return status
}

func (c *Controller) PairingOpen(_ context.Context, name string) (server.ServerPairingOpenOutput, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if err := c.allowed(); err != nil {
		return server.ServerPairingOpenOutput{}, fmt.Errorf("forbidden: pairing is turned off by this machine's device policy: %w", err)
	}
	if err := c.openInvitationLocked(name); err != nil {
		return server.ServerPairingOpenOutput{}, err
	}
	if err := c.startLocked(); err != nil {
		c.closeInvitationLocked()
		return server.ServerPairingOpenOutput{}, err
	}
	info, err := tailcat.ParseAddr(c.transports[0].TailcatAddr())
	if err != nil {
		return server.ServerPairingOpenOutput{}, errors.New("could not encode the pairing address")
	}
	address := pairAddress{info: info, relays: c.state.RelayIDs}
	return server.ServerPairingOpenOutput{Pairing: c.statusLocked(), Link: invitationLink(address.encode(), c.name, c.invite)}, nil
}

func (c *Controller) openInvitationLocked(name string) error {
	if name == "" {
		name, _ = os.Hostname()
	}
	if !validLabel(name) {
		return errors.New("bad_request: invalid pairing name")
	}
	c.expireLocked()
	c.closeInvitationLocked()
	var token [16]byte
	rand.Read(token[:])
	c.invite, c.name, c.until = base64.RawURLEncoding.EncodeToString(token[:]), name, time.Now().UTC().Add(window)
	return nil
}

func (c *Controller) PairingClose(context.Context) (server.ServerPairingStatus, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.expireLocked()
	state := c.statusLocked().State
	c.closeInvitationLocked()
	status := c.statusLocked()
	status.State = state
	return status, nil
}

func (c *Controller) PairingConfirm(_ context.Context, selector string) (server.ServerPairingStatus, error) {
	return c.decide(selector, true)
}

func (c *Controller) PairingReject(_ context.Context, selector string) (server.ServerPairingStatus, error) {
	return c.decide(selector, false)
}

func (c *Controller) decide(selector string, accept bool) (server.ServerPairingStatus, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.expireLocked()
	if err := c.allowed(); err != nil {
		return c.statusLocked(), fmt.Errorf("forbidden: %w", err)
	}
	pending := c.pending
	if pending == nil {
		return c.statusLocked(), errors.New("not_found: no device is waiting to pair")
	}
	code := strings.ReplaceAll(pending.status.Code, " ", "")
	if !deviceMatches(pending.status.DeviceID, selector) && strings.ReplaceAll(selector, " ", "") != code {
		return c.statusLocked(), errors.New("not_found: the device waiting to pair has a different ID and code")
	}
	if accept && c.deviceLocked(pending.peer) < 0 {
		next := c.state
		next.Devices = append(slices.Clone(next.Devices), Device{pending.peer, server.ServerPairingDevice{
			ID: pending.status.DeviceID, Name: pending.status.Name, PairedAt: time.Now().UTC(),
		}})
		if err := writePairedDevices(c.dir, next.Devices); err != nil {
			return c.statusLocked(), err
		}
		c.state = next
	}
	c.pending = nil
	if accept {
		c.closeInvitationLocked()
		c.recordDecisionLocked(pending.peer, "allowed")
	} else {
		c.recordDecisionLocked(pending.peer, "refused")
	}
	return c.statusLocked(), nil
}

func (c *Controller) recordDecisionLocked(peer key.NodePublic, result string) {
	c.decisions[peer] = decision{result, time.Now().Add(window)}
}

func deviceMatches(id, selector string) bool {
	return selector != "" && (strings.HasPrefix(id, selector) || strings.HasPrefix(strings.TrimPrefix(id, "nodekey:"), selector))
}

func (c *Controller) PairingRemove(_ context.Context, selector string) (server.ServerPairingStatus, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if selector == "" {
		return c.statusLocked(), errors.New("not_found: no paired device matches")
	}
	index := -1
	for i, device := range c.state.Devices {
		if !deviceMatches(device.Status.ID, selector) && device.Status.Name != selector {
			continue
		}
		if index >= 0 {
			return c.statusLocked(), fmt.Errorf("conflict: more than one paired device matches %q", selector)
		}
		index = i
	}
	if index < 0 {
		return c.statusLocked(), fmt.Errorf("not_found: no paired device has the ID or name %q", selector)
	}
	peer := c.state.Devices[index].Key
	next := c.state
	next.Devices = slices.Delete(slices.Clone(next.Devices), index, index+1)
	if err := writePairedDevices(c.dir, next.Devices); err != nil {
		return c.statusLocked(), err
	}
	c.state = next
	delete(c.decisions, peer)
	for conn := range c.connections[peer] {
		_ = conn.Close()
	}
	delete(c.connections, peer)
	for _, tc := range c.transports {
		go tc.DisconnectClient(peer)
	}
	return c.statusLocked(), nil
}

func (c *Controller) deviceLocked(peer key.NodePublic) int {
	return slices.IndexFunc(c.state.Devices, func(d Device) bool { return d.Key == peer })
}

type connectionKey struct{}
type transportKey struct{}
type principalKey struct{}

func Principal(ctx context.Context) (string, bool) {
	name, ok := ctx.Value(principalKey{}).(string)
	return name, ok
}

func (c *Controller) serve(tc *tailcat.Server, w http.ResponseWriter, r *http.Request) {
	conn, ok := r.Context().Value(connectionKey{}).(net.Conn)
	if !ok {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	peer, ok := tc.PeerKey(conn.RemoteAddr())
	if !ok || c.allowed() != nil {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	if r.URL.Path == pairPath {
		c.join(w, r, peer)
		return
	}
	c.mu.Lock()
	index := c.deviceLocked(peer)
	if !slices.Contains(c.transports, tc) || index < 0 {
		c.mu.Unlock()
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	name := c.state.Devices[index].Status.Name
	if c.connections[peer] == nil {
		c.connections[peer] = make(map[net.Conn]struct{})
	}
	c.connections[peer][conn] = struct{}{}
	c.mu.Unlock()
	defer func() {
		c.mu.Lock()
		delete(c.connections[peer], conn)
		c.mu.Unlock()
	}()
	c.handler.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), principalKey{}, name)))
}

type joinInput struct {
	Token string `json:"token"`
	Name  string `json:"name"`
}

type joinResult struct {
	State string `json:"state"`
	Code  string `json:"code,omitempty"`
}

func (c *Controller) join(w http.ResponseWriter, r *http.Request, peer key.NodePublic) {
	w.Header().Set("Cache-Control", "no-store")
	switch r.Method {
	case http.MethodPost:
		c.submit(w, r, peer)
	case http.MethodGet, http.MethodDelete:
		c.mu.Lock()
		defer c.mu.Unlock()
		c.expireLocked()
		if c.allowed() != nil {
			http.Error(w, "pairing is disabled", http.StatusForbidden)
			return
		}
		if r.Method == http.MethodDelete {
			if c.pending != nil && c.pending.peer == peer {
				c.pending = nil
			}
			delete(c.decisions, peer)
			w.WriteHeader(http.StatusNoContent)
			return
		}
		if d, ok := c.decisions[peer]; ok {
			writeJoinResult(w, joinResult{State: d.result})
			return
		}
		if c.pending != nil && c.pending.peer == peer {
			writeJoinResult(w, waiting(c.pending))
			return
		}
		http.Error(w, "no request is waiting", http.StatusNotFound)
	default:
		w.Header().Set("Allow", "POST, GET, DELETE")
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
	}
}

func (c *Controller) submit(w http.ResponseWriter, r *http.Request, peer key.NodePublic) {
	var input joinInput
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&input); err != nil ||
		strings.TrimSpace(input.Name) == "" || len(input.Name) > 255 || strings.ContainsFunc(input.Name, unicode.IsControl) {
		http.Error(w, "invalid pairing request", http.StatusBadRequest)
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.expireLocked()
	if c.invite == "" || c.allowed() != nil || subtle.ConstantTimeCompare([]byte(input.Token), []byte(c.invite)) != 1 {
		http.Error(w, "the pairing link no longer works", http.StatusForbidden)
		return
	}
	if c.pending != nil {
		if c.pending.peer == peer {
			writeJoinResult(w, waiting(c.pending))
			return
		}
		http.Error(w, "another device is waiting to pair", http.StatusConflict)
		return
	}
	random, err := rand.Int(rand.Reader, big.NewInt(1000000))
	if err != nil {
		http.Error(w, "could not generate a pairing code", http.StatusInternalServerError)
		return
	}
	code := fmt.Sprintf("%06d", random.Int64())
	p := &request{peer: peer, status: server.ServerPairingRequest{
		DeviceID: peer.String(), Name: input.Name, Code: code[:3] + " " + code[3:], RequestedAt: time.Now().UTC(),
	}}
	delete(c.decisions, peer)
	c.pending = p
	writeJoinResult(w, waiting(p))
}

func waiting(p *request) joinResult {
	return joinResult{State: "waiting", Code: strings.ReplaceAll(p.status.Code, " ", "")}
}

func writeJoinResult(w http.ResponseWriter, result joinResult) {
	w.Header().Set("Content-Type", "application/json")
	if result.State == "allowed" {
		w.Header().Set("Connection", "close")
	}
	_ = json.NewEncoder(w).Encode(result)
}
