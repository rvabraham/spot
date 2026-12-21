package http

import (
	"context"
	"encoding/base64"
	"reflect"
	"sync"
	"time"

	"github.com/rvabraham/spot/server/internal/netapi/control"
	"github.com/rvabraham/spot/server/sdk/apitypes"
)

const controlReconnectGrace = 2 * time.Minute

type reconnectClients struct {
	mu     sync.Mutex
	tokens map[string]*reconnectClient
	closed bool
}

type reconnectClient struct {
	scope *connectionScope
	timer *time.Timer
}

func (r *reconnectClients) close() {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.closed = true
	for _, client := range r.tokens {
		if client.timer != nil {
			client.timer.Stop()
		}
	}
	r.tokens = nil
}

func reconnectPrincipal(ctx context.Context) fixturePrincipal {
	p := principalFor(ctx)
	// A new relay process or TCP connection can have a different PID or address.
	p.PID, p.Remote, p.Path = nil, "", nil
	return p
}

func (s *SessionControl) connectionScope(ctx context.Context, token string) (context.Context, func(error), error) {
	if token != "" {
		raw, err := base64.RawURLEncoding.DecodeString(token)
		if err != nil || len(raw) != 16 {
			return ctx, nil, control.InvalidHello()
		}
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.closed {
		return ctx, nil, &control.StoppingError{}
	}
	r := &s.reconnects
	r.mu.Lock()
	defer r.mu.Unlock()
	ctx, _ = newConnectionScope(ctx)
	scope := ctx.Value(connectionKey{}).(*connectionScope)
	if previous := r.tokens[token]; previous != nil {
		old := previous.scope
		if previous.timer == nil || !reflect.DeepEqual(reconnectPrincipal(ctx), reconnectPrincipal(old.ctx)) {
			return ctx, nil, &control.RefusedError{Reason: "control reconnect refused"}
		}
		previous.timer.Stop()
		scope.id, scope.token, scope.attached, scope.resumed = old.id, old.token, old.attached, true
	}
	scope.data = &s.data
	scope.fixture = &s.fixture
	scope.config = &s.config
	scope.presentation = s.blockPresentation()
	scope.subscribe = s.events.SubscribeLive
	scope.publish = s.events.Publish
	scope.startEvents()
	scope.sessionExists = func(id apitypes.SessionID) bool { _, err := s.lookup(id); return err == nil }
	if r.tokens == nil {
		r.tokens = make(map[string]*reconnectClient)
	}
	client := &reconnectClient{scope: scope}
	r.tokens[scope.token] = client
	if scope.resumed {
		for id, sess := range scope.attached {
			if _, err := sess.Resume(scope.id); err != nil {
				scope.detach(id)
			} else {
				s.publishSessionClientConnection(id, scope.id, "connected")
			}
		}
		scope.fixture.setClientConnection(scope, nil)
	} else {
		scope.fixture.addClient(ctx, scope)
		for _, client := range scope.fixture.clientsFor(apitypes.SessionID{}, false) {
			if client.ID == scope.id {
				_, _ = s.events.Publish("client_joined", map[string]any{"client": client})
				break
			}
		}
	}
	return ctx, func(err error) { s.closeControlClient(client, err) }, nil
}

func (s *SessionControl) closeControlClient(client *reconnectClient, err error) {
	scope := client.scope
	s.data.removeOwner(scope.id)
	scope.closeResources()
	r := &s.reconnects
	r.mu.Lock()
	if !r.closed && control.IsConnectionLost(err) {
		now := time.Now().UTC()
		scope.fixture.setClientConnection(scope, &now)
		for id, sess := range scope.attached {
			sess.Suspend(scope.id)
			s.publishSessionClientConnection(id, scope.id, "lost")
		}
		client.timer = time.AfterFunc(controlReconnectGrace, func() {
			r.mu.Lock()
			if r.tokens[scope.token] != client {
				r.mu.Unlock()
				return
			}
			delete(r.tokens, scope.token)
			r.mu.Unlock()
			s.removeControlClient(scope)
		})
		r.mu.Unlock()
		return
	}
	delete(r.tokens, scope.token)
	r.mu.Unlock()
	for id := range scope.attached {
		s.publishSessionClientConnection(id, scope.id, "lost")
	}
	s.removeControlClient(scope)
}

func (s *SessionControl) removeControlClient(scope *connectionScope) {
	for id := range scope.attached {
		scope.detach(id)
	}
	scope.fixture.removeClient(scope.id)
	_, _ = s.events.Publish("client_left", map[string]string{"client_id": scope.id})
	s.mu.Lock()
	s.maybeExitEmptyLocked()
	s.mu.Unlock()
}
