package devicepair

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"math/big"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/rvabraham/spot/server/internal/server"
	"github.com/tailscale/tailcat"
	"tailscale.com/tailcfg"
	"tailscale.com/types/key"
)

const (
	window   = 5 * time.Minute
	pairPath = "/spot/pair"
)

type Device struct {
	Key    key.NodePublic
	Status server.ServerPairingDevice
}

type State struct {
	Key         key.NodePrivate
	PSK         tailcat.PresharedKey
	RelayRegion *tailcfg.DERPRegion
	Devices     []Device
}

type request struct {
	status server.ServerPairingRequest
	peer   key.NodePublic
	answer chan bool
}

type Controller struct {
	mu           sync.Mutex
	path         string
	ctx          context.Context
	allowed      func() error
	handler      http.Handler
	state        State
	transport    *tailcat.Server
	http         *http.Server
	cancel       context.CancelFunc
	connections  map[key.NodePublic]map[net.Conn]struct{}
	invite, name string
	until        time.Time
	pending      *request
}

func New(ctx context.Context, root string, handler http.Handler, allowed func() error) (*Controller, error) {
	c := &Controller{
		path: filepath.Join(root, "pairing", "server.json"), ctx: ctx, handler: handler, allowed: allowed,
		connections: make(map[key.NodePublic]map[net.Conn]struct{}),
	}
	if err := readPrivate(c.path, &c.state); err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, err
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
		if c.allowed() != nil || c.invite == "" && len(c.state.Devices) == 0 {
			c.stopLocked()
		} else if c.transport == nil {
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
	if c.transport != nil {
		return nil
	}
	if c.state.Key.IsZero() {
		keys := tailcat.NewPrivateKey()
		c.state.Key, c.state.PSK = keys.Private, keys.Public.PresharedKey
	}
	ctx, cancel := context.WithCancel(c.ctx)
	tc := &tailcat.Server{
		Key: c.state.Key, PresharedKey: c.state.PSK, Region: c.state.RelayRegion,
		Logf: func(string, ...any) {},
		AllowClient: func(peer key.NodePublic) bool {
			c.mu.Lock()
			defer c.mu.Unlock()
			return ctx.Err() == nil && c.allowed() == nil && (c.deviceLocked(peer) >= 0 ||
				(c.invite != "" && time.Now().Before(c.until)))
		},
	}
	start, stop := context.WithTimeout(ctx, 8*time.Second)
	defer stop()
	ln, err := tc.Listen(start, "tcp", ":80")
	if err != nil {
		cancel()
		_ = tc.Close()
		return errors.New("could not start the pairing transport")
	}
	info, err := tailcat.ParseAddr(tc.TailcatAddr())
	if err == nil {
		if len(info.Region) == 0 {
			err = errors.New("pairing transport did not provide a relay region")
		} else {
			c.state.RelayRegion = info.Region[0]
			err = writePrivate(c.path, &c.state)
		}
	}
	if err != nil {
		cancel()
		_ = ln.Close()
		_ = tc.Close()
		return err
	}
	srv := &http.Server{
		BaseContext:       func(net.Listener) context.Context { return ctx },
		ReadHeaderTimeout: 5 * time.Second,
		ConnContext: func(ctx context.Context, conn net.Conn) context.Context {
			return context.WithValue(ctx, connectionKey{}, conn)
		},
		Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			c.serve(tc, w, r)
		}),
	}
	c.transport, c.http, c.cancel = tc, srv, cancel
	go srv.Serve(ln)
	return nil
}

func (c *Controller) stopLocked() {
	c.closeInvitationLocked()
	if c.transport == nil {
		return
	}
	c.cancel()
	for _, conns := range c.connections {
		for conn := range conns {
			_ = conn.Close()
		}
	}
	clear(c.connections)
	srv, tc := c.http, c.transport
	c.transport, c.http, c.cancel = nil, nil, nil
	go func() {
		_ = srv.Close()
		_ = tc.Close()
	}()
}

func (c *Controller) expireLocked() {
	if c.invite != "" && !time.Now().Before(c.until) {
		c.closeInvitationLocked()
	}
}

func (c *Controller) closeInvitationLocked() {
	c.invite, c.name, c.until = "", "", time.Time{}
	if c.pending != nil {
		c.pending.answer <- false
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
	c.expireLocked()
	if c.invite == "" {
		if name == "" {
			name, _ = os.Hostname()
		}
		if !validLabel(name) {
			return server.ServerPairingOpenOutput{}, errors.New("bad_request: invalid pairing name")
		}
		c.invite, c.name, c.until = randomHex(24), name, time.Now().UTC().Add(window)
	}
	if err := c.startLocked(); err != nil {
		c.closeInvitationLocked()
		return server.ServerPairingOpenOutput{}, err
	}
	link := url.URL{Scheme: "spot", Host: "pair", RawQuery: url.Values{
		"a": {string(c.transport.TailcatAddr())}, "n": {c.name}, "t": {c.invite},
	}.Encode()}
	return server.ServerPairingOpenOutput{Pairing: c.statusLocked(), Link: link.String()}, nil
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
	if selector != pending.status.DeviceID && strings.ReplaceAll(selector, " ", "") != code {
		return c.statusLocked(), errors.New("not_found: the device waiting to pair doesn't match that ID or code")
	}
	if accept && c.deviceLocked(pending.peer) < 0 {
		next := c.state
		next.Devices = append(slices.Clone(next.Devices), Device{pending.peer, server.ServerPairingDevice{
			ID: pending.status.DeviceID, Name: pending.status.Name, PairedAt: time.Now().UTC(),
		}})
		if err := writePrivate(c.path, &next); err != nil {
			return c.statusLocked(), err
		}
		c.state = next
	}
	c.pending = nil
	if accept {
		c.closeInvitationLocked()
	}
	pending.answer <- accept
	return c.statusLocked(), nil
}

func (c *Controller) PairingRemove(_ context.Context, selector string) (server.ServerPairingStatus, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if selector == "" {
		return c.statusLocked(), errors.New("not_found: no paired device matches")
	}
	index := -1
	for i, device := range c.state.Devices {
		if !strings.HasPrefix(device.Status.ID, selector) && device.Status.Name != selector {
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
	if err := writePrivate(c.path, &next); err != nil {
		return c.statusLocked(), err
	}
	c.state = next
	for conn := range c.connections[peer] {
		_ = conn.Close()
	}
	delete(c.connections, peer)
	if tc := c.transport; tc != nil {
		go tc.DisconnectClient(peer)
	}
	return c.statusLocked(), nil
}

func (c *Controller) deviceLocked(peer key.NodePublic) int {
	return slices.IndexFunc(c.state.Devices, func(d Device) bool { return d.Key == peer })
}

type connectionKey struct{}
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
	if r.URL.Path == pairPath && r.Method == http.MethodPost {
		c.join(w, r, peer)
		return
	}
	c.mu.Lock()
	index := c.deviceLocked(peer)
	if c.transport != tc || index < 0 {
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

type joinInput struct{ Token, Name string }
type joinResult struct {
	Code     string
	Accepted *bool
}

func (c *Controller) join(w http.ResponseWriter, r *http.Request, peer key.NodePublic) {
	var input joinInput
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&input); err != nil ||
		strings.TrimSpace(input.Name) == "" || len(input.Name) > 255 || strings.ContainsFunc(input.Name, unicode.IsControl) {
		http.Error(w, "invalid pairing request", http.StatusBadRequest)
		return
	}
	c.mu.Lock()
	c.expireLocked()
	if c.invite == "" || c.allowed() != nil || subtle.ConstantTimeCompare([]byte(input.Token), []byte(c.invite)) != 1 {
		c.mu.Unlock()
		http.Error(w, "the pairing link no longer works", http.StatusForbidden)
		return
	}
	if c.pending != nil {
		c.mu.Unlock()
		http.Error(w, "another device is waiting to pair", http.StatusConflict)
		return
	}
	random, err := rand.Int(rand.Reader, big.NewInt(1000000))
	if err != nil {
		c.mu.Unlock()
		http.Error(w, "could not generate a pairing code", http.StatusInternalServerError)
		return
	}
	code := fmt.Sprintf("%06d", random.Int64())
	p := &request{peer: peer, answer: make(chan bool, 1), status: server.ServerPairingRequest{
		DeviceID: randomHex(16), Name: input.Name, Code: code[:3] + " " + code[3:], RequestedAt: time.Now().UTC(),
	}}
	c.pending = p
	c.mu.Unlock()
	defer func() {
		c.mu.Lock()
		defer c.mu.Unlock()
		if c.pending == p {
			c.pending = nil
		}
	}()
	w.Header().Set("Content-Type", "application/json")
	encoder := json.NewEncoder(w)
	if err := encoder.Encode(joinResult{Code: p.status.Code}); err != nil {
		return
	}
	if err := http.NewResponseController(w).Flush(); err != nil {
		return
	}
	select {
	case <-r.Context().Done():
	case accepted := <-p.answer:
		_ = encoder.Encode(joinResult{Accepted: &accepted})
	}
}

func randomHex(size int) string {
	b := make([]byte, size)
	rand.Read(b)
	return hex.EncodeToString(b)
}
