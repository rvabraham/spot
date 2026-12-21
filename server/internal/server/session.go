package server

import (
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"github.com/rvabraham/spot/server/internal/session"
	"github.com/rvabraham/spot/server/sdk/apitypes"
)

type SessionAdmissionClosedError struct{}

func (*SessionAdmissionClosedError) Error() string {
	return "server is shutting down and is not accepting new sessions"
}

type SessionAdmissionLimitedError struct{ Limit int }

func (e *SessionAdmissionLimitedError) Error() string {
	return fmt.Sprintf("server already has its maximum of %d sessions; destroy one before creating another", e.Limit)
}

type SessionNotFoundError struct {
	SessionID apitypes.SessionID
	Before    bool
}

func (e *SessionNotFoundError) Error() string {
	if e.Before {
		return fmt.Sprintf("before session %s not found", e.SessionID)
	}
	return fmt.Sprintf("session %s not found", e.SessionID)
}

func (*SessionNotFoundError) ErrorCode() apitypes.ErrorCode { return "session_not_found" }

type sessionState struct {
	session  *session.Session
	unlisten func()
}

type sessionEvent struct {
	sessionID apitypes.SessionID
	payload   apitypes.SessionEventPayload
}

// ? The clean event payload types cover only this subset of the SDK envelopes.
func (e sessionEvent) MarshalJSON() ([]byte, error) {
	kind := ""
	switch e.payload.(type) {
	case apitypes.ActiveWindowChanged:
		kind = "active_window_changed"
	case apitypes.SessionLabelChanged:
		kind = "session_label_changed"
	case apitypes.SessionViewChanged:
		kind = "session_view_changed"
	case apitypes.WindowClosed:
		kind = "window_closed"
	case apitypes.BlockClosed:
		kind = "block_closed"
	case apitypes.BlockOwnerChanged:
		kind = "block_owner_changed"
	case apitypes.WindowCreated:
		kind = "window_created"
	case apitypes.WindowLabelChanged:
		kind = "window_label_changed"
	}
	return json.Marshal(map[string]any{"type": "session_event", "payload": map[string]any{
		"session_id": e.sessionID, "event": map[string]any{"type": kind, "payload": e.payload},
	}})
}

// ? Session creation is not wired to the native router.
type Sessions struct {
	setup           func([]session.Option) []session.Option
	mu              sync.RWMutex
	sessions        map[apitypes.SessionID]sessionState
	held            map[apitypes.SessionID]*heldSession
	order           []apitypes.SessionID
	accepting       bool
	creating        int
	closing         int
	activityChanged chan struct{}
	activityCond    *sync.Cond
	limits          Limits
	blockLimiter    *session.BlockLimiter
	checkpoint      atomic.Pointer[func(apitypes.SessionID, *session.Block)]
	focus           focusHistories
	retries         idempotencyCache
	emit            func(event)
}

type SessionOption func(*Sessions)

func WithLimits(limits Limits) SessionOption {
	return func(s *Sessions) { s.limits = limits.normalized() }
}

func NewSessions(emit func(event), opts ...SessionOption) *Sessions {
	if emit == nil {
		emit = func(event) {}
	}
	s := &Sessions{
		sessions:        make(map[apitypes.SessionID]sessionState),
		accepting:       true,
		activityChanged: make(chan struct{}),
		emit:            emit,
		retries:         idempotencyCache{lifetime: time.Minute, max: 1024},
	}
	s.activityCond = sync.NewCond(&s.mu)
	for _, opt := range opts {
		opt(s)
	}
	s.blockLimiter = session.NewBlockLimiter(s.limits.Blocks)
	return s
}

func (s *Sessions) Count() int {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return len(s.sessions)
}

func (s *Sessions) Activity() (int, <-chan struct{}) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return len(s.sessions) + len(s.held) + s.creating + s.closing, s.activityChanged
}

func (s *Sessions) finishClose() {
	s.mu.Lock()
	s.closing--
	s.signalActivityLocked()
	if s.closing == 0 {
		s.activityCond.Broadcast()
	}
	s.mu.Unlock()
}

func (s *Sessions) signalActivityLocked() {
	close(s.activityChanged)
	s.activityChanged = make(chan struct{})
}

func (s *Sessions) Close() {
	s.mu.Lock()
	s.accepting = false
	s.mu.Unlock()
	s.freeHeld()
	all := s.reset()
	var workers sync.WaitGroup
	limit := make(chan struct{}, 64)
	for _, entry := range all {
		limit <- struct{}{}
		workers.Add(1)
		go func(entry sessionState) {
			defer workers.Done()
			defer func() { <-limit }()
			entry.session.Close()
			entry.unlisten()
			s.finishClose()
		}(entry)
	}
	workers.Wait()
	s.mu.Lock()
	for s.creating != 0 || s.closing != 0 {
		s.activityCond.Wait()
	}
	s.mu.Unlock()
}

func (s *Sessions) reserveCreate() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.accepting {
		return &SessionAdmissionClosedError{}
	}
	if n := s.limits.Sessions; n > 0 && len(s.sessions)+len(s.held)+s.creating+s.closing >= n {
		return &SessionAdmissionLimitedError{Limit: n}
	}
	s.creating++
	s.signalActivityLocked()
	return nil
}

func (s *Sessions) cancelCreate() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.finishCreateLocked()
	s.signalActivityLocked()
}

func (s *Sessions) finishCreateLocked() {
	s.creating--
	if s.creating == 0 {
		s.activityCond.Broadcast()
	}
}

func (s *Sessions) publishCreate(sess *session.Session) error {
	id := sess.ID()
	unlisten := s.listen(sess)
	s.mu.Lock()
	if !s.accepting {
		s.mu.Unlock()
		unlisten()
		return &SessionAdmissionClosedError{}
	}
	if s.sessions[id].session != nil || s.held[id] != nil {
		s.mu.Unlock()
		unlisten()
		return fmt.Errorf("session %s already exists", id)
	}
	s.sessions[id] = sessionState{sess, unlisten}
	s.order = append(s.order, id)
	s.finishCreateLocked()
	s.signalActivityLocked()
	s.mu.Unlock()
	return nil
}

func (s *Sessions) SessionOptions() []session.Option {
	opts := []session.Option{
		session.WithBlockLimiter(s.blockLimiter),
		session.WithMaxWindowsPerSession(s.limits.WindowsPerSession),
		session.WithMaxPanesPerWindow(s.limits.PanesPerWindow),
		func(sess *session.Session) error {
			return session.WithBlockCheckpoint(func(block *session.Block) {
				if checkpoint := s.checkpoint.Load(); checkpoint != nil {
					(*checkpoint)(sess.ID(), block)
				}
			})(sess)
		},
	}
	if s.setup != nil {
		opts = s.setup(opts)
	}
	return opts
}

// ? The fixture takes prebuilt session options rather than a wire creation request.
func (s *Sessions) create(opts ...session.Option) (*session.Session, error) {
	return s.createInitialized(nil, opts...)
}

func (s *Sessions) createInitialized(initialize func(*session.Session) error, opts ...session.Option) (*session.Session, error) {
	if err := s.reserveCreate(); err != nil {
		return nil, err
	}
	published := false
	defer func() {
		if !published {
			s.cancelCreate()
		}
	}()
	sess, err := session.New(append(opts, s.SessionOptions()...)...)
	if err != nil {
		return nil, err
	}
	if initialize != nil {
		if err := initialize(sess); err != nil {
			sess.Close()
			return nil, err
		}
	}
	if err = s.publishCreate(sess); err != nil {
		sess.Close()
		return nil, err
	}
	published = true
	s.emit(ListedSession{sess.ID(), sess.Label()})
	return sess, nil
}

func (s *Sessions) Lookup(id apitypes.SessionID) (*session.Session, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	state, ok := s.sessions[id]
	return state.session, ok
}

func (s *Sessions) All() []*session.Session {
	s.mu.RLock()
	defer s.mu.RUnlock()
	all := make([]*session.Session, 0, len(s.order))
	for _, id := range s.order {
		all = append(all, s.sessions[id].session)
	}
	return all
}

func (s *Sessions) listen(sess *session.Session) func() {
	id := sess.ID()
	return sess.EventListenerFunc(func(payload apitypes.SessionEventPayload) {
		s.emit(sessionEvent{sessionID: id, payload: payload})
	})
}

func (s *Sessions) Adopt(sess *session.Session) error {
	if sess == nil {
		return errors.New("nil session")
	}
	unlisten := s.listen(sess)
	s.mu.Lock()
	id := sess.ID()
	switch {
	case !s.accepting:
		s.mu.Unlock()
		unlisten()
		return &SessionAdmissionClosedError{}
	case s.sessions[id].session != nil || s.held[id] != nil:
		s.mu.Unlock()
		unlisten()
		return fmt.Errorf("session %s already exists", id)
	}
	s.sessions[id] = sessionState{sess, unlisten}
	s.order = append(s.order, id)
	s.signalActivityLocked()
	s.mu.Unlock()
	return nil
}

type ListedSession struct {
	SessionID apitypes.SessionID `json:"session_id"`
	Label     apitypes.Label     `json:"label"`
}

func (s *Sessions) snapshot() []ListedSession {
	all := s.All()
	result := make([]ListedSession, 0, len(all))
	for _, sess := range all {
		result = append(result, ListedSession{sess.ID(), sess.Label()})
	}
	return result
}

func (s *Sessions) Move(id apitypes.SessionID, before *apitypes.SessionID) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	i := slices.Index(s.order, id)
	if i < 0 {
		return &SessionNotFoundError{SessionID: id}
	}
	j := len(s.order)
	if before != nil {
		if *before == id {
			return errors.New("before_session_id must identify a different session")
		}
		j = slices.Index(s.order, *before)
		if j < 0 {
			return &SessionNotFoundError{SessionID: *before, Before: true}
		}
	}
	if j > i {
		j--
	}
	s.order = slices.Delete(s.order, i, i+1)
	s.order = slices.Insert(s.order, j, id)
	return nil
}

func (s *Sessions) remove(id apitypes.SessionID) (sessionState, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	entry, ok := s.sessions[id]
	if !ok {
		return sessionState{}, &SessionNotFoundError{SessionID: id}
	}
	delete(s.sessions, id)
	s.order = slices.DeleteFunc(s.order, func(sessionID apitypes.SessionID) bool { return id == sessionID })
	s.closing++
	s.signalActivityLocked()
	return entry, nil
}

func (s *Sessions) reset() []sessionState {
	s.mu.Lock()
	defer s.mu.Unlock()
	all := make([]sessionState, 0, len(s.order))
	for _, id := range s.order {
		all = append(all, s.sessions[id])
	}
	clear(s.sessions)
	s.order = nil
	s.closing += len(all)
	s.signalActivityLocked()
	return all
}

// ? The fixture retains an undoable session until shutdown; native client undo owns the callbacks.
func (s *Sessions) destroy(id apitypes.SessionID, undoable bool) error {
	if undoable {
		if _, _, ok := s.hold(id); ok {
			return nil
		}
	}
	entry, err := s.remove(id)
	if err != nil {
		return err
	}
	defer s.finishClose()
	entry.session.Close()
	entry.unlisten()
	return nil
}
