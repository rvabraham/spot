package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/rvabraham/spot/server/internal/netapi"
	"github.com/rvabraham/spot/server/internal/script/lualib"
	"github.com/rvabraham/spot/server/internal/session"
	"github.com/rvabraham/spot/server/sdk/apitypes"
)

type eventBacklogError struct{}

func (eventBacklogError) Error() string { return "control event backlog exceeded" }

func (eventBacklogError) WebSocketCloseReason() string { return "event backlog exceeded" }

type StreamSessionNotAttachedError struct{ SessionID apitypes.SessionID }

func (e *StreamSessionNotAttachedError) Error() string {
	return fmt.Sprintf("stream is not attached to session %s", e.SessionID)
}

// ? The principal is supplied by the authenticated transport, not decoded from a request.
type StreamPrincipal struct {
	ClientID string
	Local    bool
	Info     StreamClientInfo
	Identity ClientIdentity
}

type Stream struct {
	server               *Server
	principal            StreamPrincipal
	label                string
	connectedAt          time.Time
	registryOrder        uint64
	ctx                  context.Context
	cancel               context.CancelFunc
	orderedGate          netapi.OrderedGate
	pending              pendingCalls
	performs             performQueue
	scriptMu             sync.Mutex
	script               lualib.Runtime
	actions              map[string]clientActionDescription
	mu                   sync.Mutex
	attached             map[apitypes.SessionID]*streamAttachment
	eventScope           string
	requestSeen          bool
	closed               bool
	suspended            bool
	generation           uint64
	graceTimer           *time.Timer
	removeServerListener func()
	eventWake            chan struct{}
	eventQueue           []Event
	eventQueueBytes      int
	eventErr             error
	lastEventSequence    uint64
	hasEventSubscriber   bool
}

type streamAttachment struct {
	session *session.Session
	ready   chan struct{}
}

type streamAPI struct{ stream *Stream }

type SessionAttachInput struct {
	SessionID apitypes.SessionID `json:"session_id"`
}

type SessionAttachOutput struct {
	ClientID string         `json:"client_id"`
	View     session.Record `json:"view"`
}

type SessionAttachAllInput struct {
	EventScope string `json:"event_scope"`
}

type SessionAttachAllOutput struct {
	Sessions []ListedSession `json:"sessions"`
}

func (s *Server) NewStream(ctx context.Context, principal StreamPrincipal) (*Stream, error) {
	if principal.ClientID == "" {
		return nil, errors.New("client ID required")
	}
	ctx, cancel := context.WithCancel(ctx)
	stream := &Stream{server: s, principal: principal, label: principal.Info.Label, ctx: ctx, cancel: cancel, connectedAt: time.Now().UTC(),
		attached: make(map[apitypes.SessionID]*streamAttachment), eventWake: make(chan struct{}, 1)}
	stream.removeServerListener = s.listeners.addFunc(stream.dispatchEvent, nil)
	if err := s.streams.add(stream); err != nil {
		stream.Close()
		return nil, err
	}
	stream.reportConnection("client_joined")
	context.AfterFunc(ctx, stream.Close)
	return stream, nil
}

func (s *Stream) Principal() StreamPrincipal       { return s.principal }
func (s *Stream) OrderedGate() *netapi.OrderedGate { return &s.orderedGate }
func (s *Stream) APIHandler() streamAPI            { return streamAPI{s} }

// ? Only session attachment control and the reconstructed server routes are dispatched.
func (api streamAPI) ServeAPI(ctx context.Context, req Request) (any, error) {
	s := api.stream
	if !s.available() {
		return nil, errors.New("stream is closed")
	}
	req.Local = s.Principal().Local
	first := s.checkBootstrapFirst()
	if s.server.OrderedMethod(req.Method) || req.Method == "client.key" || req.Method == "client.set_script" || req.Method == "client.keymap" || req.Method == "client.action" || req.Method == "client.undo_close" {
		gate := s.OrderedGate()
		if err := gate.Acquire(ctx); err != nil {
			return nil, err
		}
		defer gate.Release()
	}
	switch req.Method {
	case "session.bootstrap":
		if !first {
			return nil, errors.New("bad_request: session.bootstrap must be the first request")
		}
		var in BootstrapInput
		if err := decodeAPIObject(req.Payload, &in); err != nil {
			return nil, err
		}
		return s.bootstrap(ctx, in)
	case "session.attach":
		var in SessionAttachInput
		if err := decodeAPIObject(req.Payload, &in); err != nil {
			return nil, err
		}
		return s.attach(ctx, in.SessionID)
	case "session.attach_all":
		var in SessionAttachAllInput
		if err := decodeAPIObject(req.Payload, &in); err != nil {
			return nil, err
		}
		return s.attachAll(in)
	case "session.detach":
		return s.serveDetach(req.Payload)
	case "client.set_label":
		return s.serveClientSetLabel(req.Payload)
	case "client.key":
		return s.serveClientKey(ctx, req.Payload)
	case "client.keymap":
		return s.serveClientKeymap(req.Payload)
	case "client.action":
		return s.serveClientAction(ctx, req.Payload)
	case "client.set_script":
		return s.serveClientSetScript(ctx, req.Payload)
	case "client.reply":
		return s.serveClientReply(req.Payload)
	case "client.undo_close":
		return s.serveClientUndoClose(ctx, req.Payload)
	case "data.connect":
		var in DataConnectInput
		if err := decodeAPIObject(req.Payload, &in); err != nil {
			return nil, err
		}
		return s.dataConnect(in)
	}
	if id, ok := streamRequestSessionID(req.Payload); ok && !s.requestAllowed(req.Method, id) {
		return nil, s.sessionAccessError(id)
	}
	ctx = context.WithValue(ctx, streamPrincipalKey{}, s.Principal())
	return s.server.ServeAPI(context.WithValue(ctx, requestingStreamKey{}, s), req)
}

// ? The stdlib decoder replaces native scanning of only the session_id field.
func streamRequestSessionID(payload json.RawMessage) (apitypes.SessionID, bool) {
	var in SessionAttachInput
	err := json.Unmarshal(payload, &in)
	return in.SessionID, err == nil && !in.SessionID.IsZero()
}

// ? Native request policies attach metadata to route descriptors.
func (s *Stream) requestAllowed(method string, id apitypes.SessionID) bool {
	switch method {
	case "block.method", "block.event", "block.close", "session.transfer_window", "session.set_label", "session.close_window":
		return s.isAttached(id)
	default:
		_, _, alias := s.server.blockMethodAlias(method)
		return !alias || s.isAttached(id)
	}
}

func (s *Stream) sessionAccessError(id apitypes.SessionID) error {
	if _, ok := s.server.sessions.Lookup(id); !ok {
		return &SessionNotFoundError{SessionID: id}
	}
	return &StreamSessionNotAttachedError{SessionID: id}
}

func (s *Stream) isAttached(id apitypes.SessionID) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.attached[id] != nil && s.attached[id].session != nil
}

func (s *Stream) isClosed() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.closed
}

func (s *Stream) available() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return !s.closed && !s.suspended
}

// ? The session registers a clean client; native view and ticket fields differ.
func (s *Stream) attach(ctx context.Context, id apitypes.SessionID) (SessionAttachOutput, error) {
	if id.IsZero() {
		return SessionAttachOutput{}, errors.New("bad_request: session_id is required")
	}
	for {
		s.mu.Lock()
		if s.closed {
			s.mu.Unlock()
			return SessionAttachOutput{}, errors.New("stream is closed")
		}
		if old := s.attached[id]; old != nil {
			sess := old.session
			s.mu.Unlock()
			if sess != nil {
				return SessionAttachOutput{ClientID: s.principal.ClientID, View: sess.View()}, nil
			}
			select {
			case <-old.ready:
				continue
			case <-ctx.Done():
				return SessionAttachOutput{}, ctx.Err()
			case <-s.ctx.Done():
				return SessionAttachOutput{}, s.ctx.Err()
			}
		}
		pending := &streamAttachment{ready: make(chan struct{})}
		s.attached[id] = pending
		s.mu.Unlock()
		sess, ok := s.server.sessions.Lookup(id)
		var err error
		if ok {
			_, err = sess.RegisterClient(s.principal.ClientID)
		} else {
			err = &SessionNotFoundError{SessionID: id}
		}
		s.mu.Lock()
		closed := s.closed
		if err != nil || closed {
			delete(s.attached, id)
		} else {
			pending.session = sess
		}
		close(pending.ready)
		s.mu.Unlock()
		if err != nil {
			return SessionAttachOutput{}, err
		}
		if closed {
			sess.DisconnectClient(s.principal.ClientID, false)
			return SessionAttachOutput{}, errors.New("stream is closed")
		}
		return SessionAttachOutput{ClientID: s.principal.ClientID, View: sess.View()}, nil
	}
}

func (s *Stream) attachAll(in SessionAttachAllInput) (SessionAttachAllOutput, error) {
	if in.EventScope != "session" && in.EventScope != "all" {
		return SessionAttachAllOutput{}, errors.New("bad_request: event_scope must be session or all")
	}
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return SessionAttachAllOutput{}, errors.New("stream is closed")
	}
	s.eventScope = in.EventScope
	s.mu.Unlock()
	return SessionAttachAllOutput{Sessions: s.server.sessions.snapshot()}, nil
}

func (s *Stream) serveDetach(payload json.RawMessage) (struct{}, error) {
	var in SessionAttachInput
	if err := decodeAPIObject(payload, &in); err != nil {
		return struct{}{}, err
	}
	if in.SessionID.IsZero() {
		return struct{}{}, errors.New("bad_request: session_id is required")
	}
	s.detach(in.SessionID)
	return struct{}{}, nil
}

func (s *Stream) detach(id apitypes.SessionID) {
	s.mu.Lock()
	entry := s.attached[id]
	if entry == nil || entry.session == nil {
		s.mu.Unlock()
		return
	}
	sess := entry.session
	pending := &streamAttachment{ready: make(chan struct{})}
	s.attached[id] = pending
	s.mu.Unlock()
	sess.DisconnectClient(s.principal.ClientID, false)
	s.mu.Lock()
	delete(s.attached, id)
	close(pending.ready)
	s.mu.Unlock()
}

func (s *Stream) LastEventSequence() uint64 {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.lastEventSequence
}

func (s *Stream) Events(ctx context.Context, send func(Event) error) error {
	s.mu.Lock()
	if s.hasEventSubscriber || s.closed || s.suspended {
		s.mu.Unlock()
		return errors.New("stream cannot accept an event subscriber")
	}
	s.hasEventSubscriber = true
	s.mu.Unlock()
	defer func() {
		s.mu.Lock()
		s.hasEventSubscriber = false
		s.mu.Unlock()
	}()
	return s.subscribeEvents(ctx, send)
}

func (s *Stream) subscribeEvents(ctx context.Context, send func(Event) error) error {
	for {
		next, err := s.nextEvent(ctx)
		if err != nil {
			return err
		}
		if err := send(next); err != nil {
			return err
		}
	}
}

func (s *Stream) nextEvent(ctx context.Context) (Event, error) {
	for {
		if err := ctx.Err(); err != nil {
			return Event{}, err
		}
		s.mu.Lock()
		if s.eventErr != nil {
			err := s.eventErr
			s.mu.Unlock()
			return Event{}, err
		}
		if err := s.ctx.Err(); err != nil {
			s.mu.Unlock()
			return Event{}, err
		}
		if len(s.eventQueue) != 0 {
			next := s.eventQueue[0]
			s.eventQueue[0] = Event{}
			s.eventQueue = s.eventQueue[1:]
			s.eventQueueBytes -= len(next.Payload)
			s.mu.Unlock()
			return next, nil
		}
		s.mu.Unlock()
		select {
		case <-s.eventWake:
		case <-ctx.Done():
			return Event{}, ctx.Err()
		case <-s.ctx.Done():
			return Event{}, s.ctx.Err()
		}
	}
}

// ? Clean event types cover only the reconstructed session lifecycle.
func (s *Stream) acceptEventLocked(ev event) bool {
	switch ev := ev.(type) {
	case sessionEvent:
		attachment := s.attached[ev.sessionID]
		return s.eventScope != "" || attachment != nil && attachment.session != nil
	case ListedSession:
		return s.eventScope != ""
	case tailscaleStatusChanged:
		return s.eventScope != ""
	case hostsChanged:
		return true
	default:
		return s.eventScope == "all"
	}
}

func (s *Stream) dispatchEvent(ev event, wire *wireEvent) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed || s.eventErr != nil || !s.acceptEventLocked(ev) {
		return
	}
	payload, err := s.eventPayloadLocked(wire)
	if err != nil {
		s.eventErr = err
		s.wakeEventsLocked()
		return
	}
	_, kind, _ := envelopeFields(payload)
	s.queueEventLocked(kind, payload)
}

func (s *Stream) eventPayloadLocked(wire *wireEvent) (json.RawMessage, error) {
	return wire.payloadAt(s.server.ControlHistory(), s.server.revision)
}

func (s *Stream) queueEventLocked(kind string, payload json.RawMessage) {
	if len(s.eventQueue) >= 256 || len(payload) > 4<<20-s.eventQueueBytes {
		s.eventErr = eventBacklogError{}
	} else {
		s.lastEventSequence++
		s.eventQueue = append(s.eventQueue, Event{Seq: s.lastEventSequence, Kind: kind, Payload: payload})
		s.eventQueueBytes += len(payload)
	}
	s.wakeEventsLocked()
}

func (s *Stream) wakeEventsLocked() {
	select {
	case s.eventWake <- struct{}{}:
	default:
	}
}

func (s *Stream) Close() { s.closeWhen(nil) }

func (s *Stream) closeWhen(shouldClose func() bool) {
	s.mu.Lock()
	if s.closed || shouldClose != nil && !shouldClose() {
		s.mu.Unlock()
		return
	}
	s.closed = true
	if s.graceTimer != nil {
		s.graceTimer.Stop()
	}
	s.cancel()
	attached := s.attached
	s.attached = nil
	s.eventQueue = nil
	s.mu.Unlock()
	s.removeServerListener()
	s.server.closeUndo.release(s)
	s.scriptMu.Lock()
	s.script.Close()
	s.scriptMu.Unlock()
	s.server.data.releaseClient(s)
	for _, entry := range attached {
		if entry.session != nil {
			entry.session.DisconnectClient(s.principal.ClientID, false)
		}
	}
	if s.server.streams.remove(s) {
		s.reportConnection("client_left")
	}
}
