package http

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"
	"time"

	"github.com/rvabraham/spot/server/internal/script/lualib"
	"github.com/rvabraham/spot/server/internal/server"
	"github.com/rvabraham/spot/server/internal/session"
	"github.com/rvabraham/spot/server/internal/sessionapi"
	"github.com/rvabraham/spot/server/sdk/apitypes"
)

type connectionScope struct {
	id            string
	token         string
	resumed       bool
	ctx           context.Context
	attached      map[apitypes.SessionID]*session.Session
	data          *dataTickets
	fixture       *fixtureState
	events        <-chan server.Event
	stopEvents    func()
	subscribe     func() (<-chan server.Event, func())
	publish       func(string, any) (uint64, error)
	eventScope    string
	apiRevision   int
	presentation  []sessionapi.BlockPresentation
	sessionExists func(apitypes.SessionID) bool
	perform       chan directedPerform
	focus         sessionapi.FocusHistory
	script        *lualib.Runtime
	config        *configState
	undo          sessionapi.CloseHistory
	dropRefs      map[string]dropDataRef
}

type connectionKey struct{}

func newConnectionScope(ctx context.Context) (context.Context, func()) {
	var id [16]byte
	_, _ = rand.Read(id[:])
	id[6] = 0x40 | id[6]&0x0f
	id[8] = 0x80 | id[8]&0x3f
	scope := &connectionScope{ctx: ctx, id: fmt.Sprintf("client:%x-%x-%x-%x-%x", id[:4], id[4:6], id[6:8], id[8:10], id[10:]), attached: make(map[apitypes.SessionID]*session.Session)}
	var token [16]byte
	_, _ = rand.Read(token[:])
	scope.token = base64.RawURLEncoding.EncodeToString(token[:])
	scope.perform = make(chan directedPerform, 1)
	return context.WithValue(ctx, connectionKey{}, scope), scope.close
}

func (c *connectionScope) close() {
	c.closeResources()
	for id := range c.attached {
		c.detach(id)
	}
}

func (c *connectionScope) closeResources() {
	c.undo.Release(apitypes.SessionID{})
	if c.script != nil {
		c.script.Close()
	}
	if c.stopEvents != nil {
		c.stopEvents()
	}
}

func (c *connectionScope) detach(id apitypes.SessionID) {
	c.undo.Release(id)
	if sess := c.attached[id]; sess != nil {
		sess.DisconnectClient(c.id, false)
		delete(c.attached, id)
		if c.fixture != nil {
			c.fixture.setAttachment(c.id, id, false)
		}
	}
}

func attachSession(ctx context.Context, sess *session.Session, args sessionTarget) (any, error) {
	scope, _ := ctx.Value(connectionKey{}).(*connectionScope)
	if scope == nil {
		return nil, errors.New("control connection required")
	}
	scope.startEvents()
	return scope.attach(sess)
}

func (scope *connectionScope) attach(sess *session.Session) (attachmentResult, error) {
	id := sess.ID()
	if scope.attached[id] == nil || !sess.HasClient(scope.id) {
		if _, err := sess.ConnectClient(scope.id); err != nil {
			return attachmentResult{}, err
		}
		scope.attached[id] = sess
		if scope.fixture != nil {
			scope.fixture.setAttachment(scope.id, id, true)
			// ? A destroy can race attachment registration.
			if scope.sessionExists != nil && !scope.sessionExists(id) {
				scope.detach(id)
				return attachmentResult{}, errors.New("session_not_found")
			}
		}
		if scope.apiRevision == PreviewRevision && scope.publish != nil && hasPluginBlock(sess) {
			_, _ = scope.publish("session_event", map[string]any{"session_id": id, "event": map[string]any{
				"type": "client_connected", "payload": map[string]any{
					"client_id": scope.id, "principal": principalFor(scope.ctx), "connected_at": time.Now(),
				},
			}})
		}
	}
	return attachmentResult{scope.id, sessionapi.View(sess.Record(), scope.presentation...)}, nil
}

type attachmentResult struct {
	ClientID string            `json:"client_id"`
	View     sessionViewResult `json:"view"`
}

func (scope *connectionScope) startEvents() {
	if scope.events == nil && scope.subscribe != nil {
		scope.events, scope.stopEvents = scope.subscribe()
	}
}

func detachSession(ctx context.Context, args sessionTarget) (any, error) {
	if args.SessionID.IsZero() {
		return nil, errors.New("bad_request: session_id is required")
	}
	scope, _ := ctx.Value(connectionKey{}).(*connectionScope)
	if scope == nil {
		return nil, errors.New("control connection required")
	}
	scope.detach(args.SessionID)
	return struct{}{}, nil
}
