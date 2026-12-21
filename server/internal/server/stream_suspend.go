package server

import (
	"cmp"
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"maps"
	"slices"
	"sync"
	"time"
)

type streamRegistry struct {
	mu        sync.Mutex
	byID      map[string]*Stream
	nextOrder uint64
	closed    bool
	byToken   map[[16]byte]*Stream
	tokens    map[*Stream][16]byte
}

func (r *streamRegistry) add(stream *Stream) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.closed {
		return errors.New("server is closed")
	}
	id := stream.principal.ClientID
	if r.byID[id] != nil {
		return errors.New("client ID already connected")
	}
	if r.byID == nil {
		r.byID = make(map[string]*Stream)
	}
	r.nextOrder++
	stream.registryOrder = r.nextOrder
	r.byID[id] = stream
	return nil
}

func (r *streamRegistry) lookup(id string) *Stream {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.byID[id]
}

func (r *streamRegistry) snapshot() []*Stream {
	r.mu.Lock()
	defer r.mu.Unlock()
	result := slices.Collect(maps.Values(r.byID))
	slices.SortFunc(result, func(a, b *Stream) int { return cmp.Compare(a.registryOrder, b.registryOrder) })
	return result
}

func (r *streamRegistry) remove(stream *Stream) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	id := stream.principal.ClientID
	registered := r.byID[id] == stream
	if registered {
		delete(r.byID, id)
	}
	delete(r.byToken, r.tokens[stream])
	delete(r.tokens, stream)
	return registered
}

func (r *streamRegistry) close() {
	r.mu.Lock()
	r.closed = true
	all := r.byID
	r.byID = nil
	r.byToken = nil
	r.tokens = nil
	r.mu.Unlock()
	for _, stream := range all {
		stream.Close()
	}
}

type ControlHello struct {
	ReconnectToken [16]byte
	APIRevision    uint32
	APIMinRevision uint32
}

type ControlWelcomeClient struct {
	ID             string
	ReconnectToken [16]byte
	Resumed        bool
}

type StreamConnection struct {
	stream     *Stream
	generation uint64
	token      [16]byte
	resumed    bool
	revision   uint32
}

func (c *StreamConnection) Stream() *Stream  { return c.stream }
func (c *StreamConnection) Revision() uint32 { return c.revision }

func (c *StreamConnection) WelcomeClient() *ControlWelcomeClient {
	return &ControlWelcomeClient{ID: c.stream.principal.ClientID, ReconnectToken: c.token, Resumed: c.resumed}
}

func (c *StreamConnection) Close() {
	c.stream.closeWhen(func() bool { return c.stream.generation == c.generation })
}

func (c *StreamConnection) Suspend() bool {
	return c.stream.suspend(c.generation)
}

func (c *StreamConnection) ConfirmWelcome() {
	c.stream.server.streams.confirmWelcome(c)
}

// ? Fixture admission supplies a stable principal and client ID before reconnect.
func (s *Server) ConnectStream(ctx context.Context, principal StreamPrincipal, hello ControlHello) (*StreamConnection, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	revision, err := s.negotiateRevision(hello.APIRevision, hello.APIMinRevision)
	if err != nil {
		return nil, err
	}
	var token [16]byte
	if _, err := rand.Read(token[:]); err != nil {
		return nil, err
	}
	if hello.ReconnectToken != ([16]byte{}) {
		return s.streams.resume(ctx, principal, hello.ReconnectToken, token, revision)
	}
	stream, err := s.NewStream(context.WithoutCancel(ctx), principal)
	if err != nil {
		return nil, err
	}
	connection := &StreamConnection{stream: stream, token: token, revision: revision}
	context.AfterFunc(ctx, func() {
		if !connection.Suspend() {
			connection.Close()
		}
	})
	return connection, nil
}

func (r *streamRegistry) confirmWelcome(c *StreamConnection) {
	r.mu.Lock()
	defer r.mu.Unlock()
	s := c.stream
	s.mu.Lock()
	defer s.mu.Unlock()
	if r.closed || s.closed || s.generation != c.generation {
		return
	}
	if r.byToken == nil {
		r.byToken = make(map[[16]byte]*Stream)
		r.tokens = make(map[*Stream][16]byte)
	}
	delete(r.byToken, r.tokens[s])
	r.byToken[c.token] = s
	r.tokens[s] = c.token
}

func (r *streamRegistry) resume(ctx context.Context, principal StreamPrincipal, previous, next [16]byte, revision uint32) (*StreamConnection, error) {
	r.mu.Lock()
	s := r.byToken[previous]
	if s == nil || !s.rebind(principal) {
		r.mu.Unlock()
		return nil, errors.New("invalid reconnect token or principal")
	}
	delete(r.byToken, previous)
	delete(r.tokens, s)
	s.mu.Lock()
	c := &StreamConnection{stream: s, generation: s.generation, token: next, resumed: true, revision: revision}
	s.mu.Unlock()
	r.mu.Unlock()
	s.checkResumedAttachments()
	s.reportConnection("client_changed")
	context.AfterFunc(ctx, func() {
		if !c.Suspend() {
			c.Close()
		}
	})
	return c, nil
}

func (s *Stream) rebind(principal StreamPrincipal) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed || !s.suspended || s.principal.ClientID != principal.ClientID ||
		s.principal.Local != principal.Local || s.principal.Identity != principal.Identity {
		return false
	}
	if s.graceTimer != nil {
		s.graceTimer.Stop()
		s.graceTimer = nil
	}
	s.generation++
	s.suspended = false
	return true
}

// ? Attachment state stays registered in the fixture while the transport is suspended.
func (s *Stream) suspend(generation uint64) bool {
	s.mu.Lock()
	if s.closed || generation != s.generation || s.server.reconnectGrace <= 0 {
		s.mu.Unlock()
		return false
	}
	if s.suspended {
		s.mu.Unlock()
		return true
	}
	s.suspended = true
	s.graceTimer = time.AfterFunc(s.server.reconnectGrace, func() {
		s.closeWhen(func() bool { return s.suspended && s.generation == generation })
	})
	s.mu.Unlock()
	s.reportConnection("client_changed")
	return true
}

func (s *Stream) reportConnection(kind string) {
	var payload any
	switch kind {
	case "client_left":
		payload = map[string]string{"client_id": s.principal.ClientID}
	default:
		payload = map[string]ClientView{"client": s.clientView()}
	}
	s.server.emitEvent(map[string]any{"type": kind, "payload": payload})
}

func (s *Stream) reportClientChanged() {
	s.reportConnection("client_changed")
}

type RevisionRange struct {
	Min, Max uint32
}

type ControlRevisionError struct {
	Server, Client RevisionRange
}

// ? Diagnostic wording is inferred from the overlapping-ranges check.
func (e *ControlRevisionError) Error() string {
	return fmt.Sprintf("incompatible control API revisions: server %d–%d, client %d–%d",
		e.Server.Min, e.Server.Max, e.Client.Min, e.Client.Max)
}

func (s *Server) negotiateRevision(maximum, minimum uint32) (uint32, error) {
	minimum = min(maximum, minimum)
	revision := min(s.revision, maximum)
	if revision < s.minRevision || revision < minimum {
		return 0, &ControlRevisionError{Server: RevisionRange{s.minRevision, s.revision}, Client: RevisionRange{minimum, maximum}}
	}
	return revision, nil
}
