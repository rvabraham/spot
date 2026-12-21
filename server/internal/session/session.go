package session

import (
	"context"
	"crypto/rand"
	"errors"
	"log/slog"
	"sync"

	"github.com/rvabraham/spot/server/internal/layout"
	"github.com/rvabraham/spot/server/sdk/apitypes"
)

// ? The sentinel name and nonzero session states are not recovered here.
var ErrSessionClosing = errors.New("session is closing")

type sessionState uint8

// ? Remaining fields and session lifecycle are not reconstructed yet.
type Session struct {
	id                      apitypes.SessionID
	label                   apitypes.Label
	defaultLabel            apitypes.Label
	flavorBlockLabels       bool
	viewRevision            uint64
	blockLimiter            *BlockLimiter
	mu                      sync.RWMutex
	state                   sessionState
	blocks                  map[apitypes.BlockID]*Block
	pendingBlocks           map[apitypes.BlockID]*PendingBlock
	maxPanesPerWindow       int
	maxWindowsPerSession    int
	windows                 []*Window
	active                  int
	publishedActiveWindowID apitypes.WindowID
	placementCond           *sync.Cond
	ownerDeliveryMu         sync.Mutex
	ownerDeliveryCond       *sync.Cond
	listenersMu             sync.Mutex
	listeners               map[[16]byte]eventListener
	actionCh                chan<- sessionAction
	wg                      sync.WaitGroup
	ctx                     context.Context
	ctxCancel               context.CancelFunc
	closed                  chan struct{}
	blockCloses             sync.WaitGroup
	creators                map[string]*Creator
	undo                    []closedPlacement
	blockUndo               []closedBlock
	decodeSnapshot          func(context.Context, []byte) error
	blockCheckpoint         func(*Block)
	clients                 map[string]*client
	dataChannels            map[*struct{ active bool }]context.CancelFunc
	owner                   string
	nextSplitID             layout.SplitID
	focusedBlockID          apitypes.BlockID
	// ? Block event conversion and delivery are represented by a callback.
	mirrorEvent func(apitypes.SessionEventPayload)
	// ? Pane focus reconciliation uses a callback until block dispatch is reconstructed.
	reconcilePaneFocus func()
}

type eventListener struct {
	deliver func(apitypes.SessionEventPayload)
	close   func()
}

func New(options ...Option) (*Session, error) {
	return newSession(apitypes.NewSessionID(), options...)
}

func newSession(id apitypes.SessionID, options ...Option) (*Session, error) {
	ctx, cancel := context.WithCancel(context.Background())
	actions := make(chan sessionAction)
	label := defaultSessionLabel(id)
	s := &Session{
		id: id, label: label, defaultLabel: label,
		active: -1, blocks: make(map[apitypes.BlockID]*Block), pendingBlocks: make(map[apitypes.BlockID]*PendingBlock),
		listeners: make(map[[16]byte]eventListener),
		creators:  make(map[string]*Creator), closed: make(chan struct{}),
		actionCh: actions, ctx: ctx, ctxCancel: cancel,
	}
	s.placementCond = sync.NewCond(&s.mu)
	s.ownerDeliveryCond = sync.NewCond(&s.ownerDeliveryMu)
	for _, option := range options {
		if option != nil {
			if err := option(s); err != nil {
				cancel()
				return nil, err
			}
		}
	}
	s.wg.Add(1)
	go func() {
		defer s.wg.Done()
		sessionLoop(ctx, s, actions)
	}()
	return s, nil
}

func sessionLoop(ctx context.Context, s *Session, actions <-chan sessionAction) {
	for {
		select {
		case <-ctx.Done():
			return
		case action := <-actions:
			s.processAction(action)
		}
	}
}

func (s *Session) ID() apitypes.SessionID { return s.id }

func (s *Session) Done() <-chan struct{} { return s.closed }

func (s *Session) Label() apitypes.Label {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.label
}

func (s *Session) SetLabel(label apitypes.Label) (uint64, error) {
	label, err := normalizeLabel(label)
	if err != nil {
		return 0, err
	}
	if label.IsZero() {
		label = s.defaultLabel
	}
	s.mu.Lock()
	if s.state != 0 {
		s.mu.Unlock()
		return 0, ErrSessionClosing
	}
	changed := label != s.label
	s.label = label
	if changed {
		s.viewRevision++
		s.emitActiveWindowChangedLocked()
		s.emitToListeners(apitypes.SessionLabelChanged{Label: label})
	}
	revision := s.viewRevision
	s.mu.Unlock()
	if changed {
		s.emitEvent(apitypes.SessionViewChanged{Revision: revision})
	}
	return revision, nil
}

func (s *Session) mutationErr() error {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.state != 0 {
		return ErrSessionClosing
	}
	return nil
}

func (s *Session) currentViewRevision() uint64 {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.viewRevision
}

// ? Client and stream shutdown uses fixture channels rather than SDK handles.
func (s *Session) Close() {
	s.mu.Lock()
	if s.state != 0 {
		s.mu.Unlock()
		<-s.closed
		return
	}
	s.state = 1
	s.placementCond.Broadcast()
	s.cancelDataChannelsLocked()
	for _, pending := range s.pendingBlocks {
		s.abortStartLocked(pending, ErrSessionClosing)
	}
	blocks := s.closeBlocksLocked(s.blocksSnapshotLocked())
	s.windows, s.active = nil, -1
	s.undo = nil
	s.blockUndo = nil
	for _, client := range s.clients {
		if client.results != nil {
			close(client.results)
		}
	}
	s.clients = nil
	s.owner = ""
	s.mu.Unlock()
	s.ctxCancel()
	s.closeBlocksTeardown(blocks)
	s.wg.Wait()
	s.mu.RLock()
	s.checkNoOpenBlocksLocked()
	s.mu.RUnlock()
	s.listenersMu.Lock()
	listeners := s.listeners
	s.listeners = nil
	s.listenersMu.Unlock()
	for _, listener := range listeners {
		if listener.close != nil {
			listener.close()
		}
	}
	close(s.closed)
}

func (s *Session) checkNoOpenBlocksLocked() {
	for _, b := range s.blocks {
		if b.state == 0 {
			slog.Error("open block after session shutdown", "block_id", b.id)
		}
	}
}

func (s *Session) EventListener(events chan<- apitypes.SessionEventPayload) func() {
	return s.addListener(func(event apitypes.SessionEventPayload) {
		select {
		case events <- event:
		default:
		}
	}, func() { close(events) })
}

func (s *Session) EventListenerFunc(deliver func(apitypes.SessionEventPayload)) func() {
	return s.addListener(deliver, func() {})
}

func (s *Session) addListener(deliver func(apitypes.SessionEventPayload), closeListener func()) func() {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.state != 0 {
		closeListener()
		return func() {}
	}
	// ? Standalone equivalent of uuid.NewRandom.
	var id [16]byte
	if _, err := rand.Read(id[:]); err != nil {
		panic(err)
	}
	id[6] = id[6]&0x0f | 0x40
	id[8] = id[8]&0x3f | 0x80

	s.listenersMu.Lock()
	defer s.listenersMu.Unlock()
	if s.listeners == nil {
		s.listeners = make(map[[16]byte]eventListener)
	}
	s.listeners[id] = eventListener{deliver: deliver, close: closeListener}
	return func() {
		s.listenersMu.Lock()
		defer s.listenersMu.Unlock()
		delete(s.listeners, id)
	}
}

func (s *Session) emitEvent(event apitypes.SessionEventPayload) {
	s.emitToListeners(event)
	if s.mirrorEvent != nil {
		s.mirrorEvent(event)
	}
	if mirrored := blockEventMirror(event); mirrored != nil {
		s.emitEventToBlocksExcept(mirrored, apitypes.BlockID{})
	}
}

func blockEventMirror(event apitypes.SessionEventPayload) apitypes.SessionEventPayload {
	switch event.(type) {
	case apitypes.SessionViewChanged:
		return event
	default:
		return nil
	}
}

func (s *Session) emitEventToBlocksExcept(event apitypes.SessionEventPayload, except apitypes.BlockID) {
	for _, block := range s.blocksSnapshot() {
		if block.id != except {
			block.queueEvent(event)
		}
	}
}

func (b *Block) queueEvent(event apitypes.SessionEventPayload) {
	select {
	case b.events <- event:
	default:
	}
}

func (s *Session) emitToListeners(event apitypes.SessionEventPayload) {
	s.listenersMu.Lock()
	defer s.listenersMu.Unlock()
	for _, listener := range s.listeners {
		listener.deliver(event)
	}
}
