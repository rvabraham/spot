package session

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"iter"
	"slices"
	"strings"
	"time"

	"github.com/rvabraham/spot/server/sdk/apitypes"
)

type client struct {
	connectedAt time.Time
	lostAt      time.Time
	results     chan TicketResult
	next        uint64
	queued      []TicketResult
	pending     int
}

// ? The fixture receives authenticated string IDs, not native principal records.
type ClientInfo struct {
	ID               string
	ConnectedAt      time.Time
	ConnectionLostAt time.Time
}

func (c ClientInfo) Description() string { return c.ID }

func (s *Session) clientsSnapshot() []ClientInfo {
	s.mu.RLock()
	defer s.mu.RUnlock()
	clients := make([]ClientInfo, 0, len(s.clients))
	for id, c := range s.clients {
		clients = append(clients, ClientInfo{id, c.connectedAt, c.lostAt})
	}
	slices.SortFunc(clients, func(a, b ClientInfo) int { return strings.Compare(a.ID, b.ID) })
	return clients
}

func (s *Session) Clients() iter.Seq[ClientInfo] { return slices.Values(s.clientsSnapshot()) }

func (s *Session) HasClient(id string) bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.clients[id] != nil
}

type TicketResult struct {
	ID    uint64
	Value any
	Err   error
}

type RawAPIAction struct {
	Target apitypes.BlockID
	Method string
	Args   json.RawMessage
}

type APICall interface{ RawAPIAction() (RawAPIAction, error) }
type APIActionReceiver interface {
	CallAPI(context.Context, string, json.RawMessage) (any, error)
}

// ? Clean receiver for incoming block input, separate from mirrored session events.
type BlockInputReceiver interface {
	BlockInput(context.Context, string, json.RawMessage) error
}

// ? The clean data source uses the fixture byte stream rather than an SDK stream.
type BlockDataSource interface {
	ServeBlockData(context.Context, string, io.ReadWriter) error
}

func (s *Session) HasBlockData(id apitypes.BlockID) error {
	return s.ValidateData(id)
}

// ? Data credentials are validated by the fixture transport; here only the block capability is checked.
func (s *Session) ValidateData(id apitypes.BlockID) error {
	return s.WithBlock(id, func(b *Block) error {
		if _, ok := b.impl.(BlockDataSource); !ok {
			return ErrBlockNotFound
		}
		return nil
	})
}

func (s *Session) ServeBlockData(ctx context.Context, id apitypes.BlockID, ref string, stream func(context.Context) io.ReadWriter) error {
	return s.ServeData(ctx, id, ref, stream)
}

// ? The fixture data channel carries an already redeemed stream reference.
func (s *Session) ServeData(ctx context.Context, id apitypes.BlockID, ref string, stream func(context.Context) io.ReadWriter) error {
	return s.WithBlock(id, func(b *Block) error {
		source, ok := b.impl.(BlockDataSource)
		if !ok {
			return ErrBlockNotFound
		}
		ctx, cancel := context.WithCancel(ctx)
		stop := context.AfterFunc(b.ctx, cancel)
		token := new(struct{ active bool })
		s.mu.Lock()
		if s.state != 0 || b.state != 0 {
			s.mu.Unlock()
			stop()
			cancel()
			return ErrBlockNotFound
		}
		if s.dataChannels == nil {
			s.dataChannels = make(map[*struct{ active bool }]context.CancelFunc)
		}
		s.dataChannels[token] = cancel
		s.mu.Unlock()
		defer func() {
			s.mu.Lock()
			delete(s.dataChannels, token)
			s.mu.Unlock()
		}()
		defer stop()
		defer cancel()
		return source.ServeBlockData(ctx, ref, stream(ctx))
	})
}

func (s *Session) cancelDataChannelsLocked() {
	for _, cancel := range s.dataChannels {
		cancel()
	}
	clear(s.dataChannels)
}

func (s *Session) SendBlockInput(ctx context.Context, id apitypes.BlockID, kind string, payload json.RawMessage) error {
	return s.DispatchBlockEvent(ctx, id, kind, payload)
}

// ? Local creators publish fixture events without the native SDK event bridge.
func (s *Session) PublishBlockEvent(id apitypes.BlockID, creator, kind string, payload json.RawMessage) {
	s.emitToListeners(apitypes.BlockEvent{BlockID: id, Creator: creator, Kind: kind, Payload: payload})
}

// ? Dispatch fixture block input instead of a native SDK event envelope.
func (s *Session) DispatchBlockEvent(ctx context.Context, id apitypes.BlockID, kind string, payload json.RawMessage) error {
	if id.IsZero() {
		return validationErrorf("block_id is required")
	}
	_, err := s.Action(ctx, id, func(ctx context.Context, _ *Session, b *Block) (any, error) {
		if receiver, ok := b.impl.(BlockInputReceiver); ok {
			return nil, receiver.BlockInput(ctx, kind, payload)
		}
		return nil, &MethodNotFoundError{Method: kind}
	})
	return blockCallError(err)
}

func blockCallError(err error) error {
	if errors.Is(err, ErrBlockUnavailable) {
		return errors.Join(ErrBlockNotFound, err)
	}
	return err
}

const ticketLimit = 32

// ? Client IDs are supplied by an authenticated caller; suspended clients retain tickets.
func (s *Session) ConnectClient(id string) (<-chan TicketResult, error) {
	return s.RegisterClient(id)
}

// ? Registration and reconnection share the fixture ticket-channel handshake.
func (s *Session) RegisterClient(id string) (<-chan TicketResult, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.state != 0 {
		return nil, ErrSessionClosing
	}
	if id == "" {
		return nil, errors.New("client ID required")
	}
	if s.clients == nil {
		s.clients = make(map[string]*client)
	}
	c := s.clients[id]
	if c == nil {
		c = &client{connectedAt: time.Now()}
		s.clients[id] = c
	}
	if c.results != nil {
		return nil, errors.New("client already connected")
	}
	c.results = make(chan TicketResult, ticketLimit)
	c.lostAt = time.Time{}
	for _, result := range c.queued {
		c.results <- result
	}
	c.queued = nil
	s.clientReconnectedLocked(id)
	for _, b := range s.blocksSnapshotLocked() {
		b.queueEvent(apitypes.BlockClientConnected{ClientID: id})
	}
	return c.results, nil
}

func (s *Session) DisconnectClient(id string, suspend bool) {
	if suspend {
		s.Suspend(id)
	} else {
		s.deregisterClient(id)
	}
}

func (s *Session) Suspend(id string) { _, _ = s.UpdateClientConnection(id, false) }

func (s *Session) Resume(id string) (<-chan TicketResult, error) {
	return s.UpdateClientConnection(id, true)
}

func (s *Session) deregisterClient(id string) { s.disconnectClient(id, false) }

// ? The native connection carries principal and connection information beyond the ticket channel.
func (s *Session) UpdateClientConnection(id string, connected bool) (<-chan TicketResult, error) {
	if connected {
		return s.RegisterClient(id)
	}
	s.disconnectClient(id, true)
	return nil, nil
}

func (s *Session) disconnectClient(id string, suspend bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	c := s.clients[id]
	if c == nil {
		return
	}
	if c.results != nil {
		close(c.results)
		if suspend {
			c.lostAt = time.Now()
			for result := range c.results {
				c.queued = append(c.queued, result)
			}
		}
		c.results = nil
	}
	if !suspend {
		delete(s.clients, id)
		if s.owner == id {
			s.owner = ""
		}
	}
	if suspend {
		s.clientLostLocked(id)
	} else {
		s.clientLeftLocked(id)
	}
}

func (s *Session) SetOwner(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.state != 0 {
		return ErrSessionClosing
	}
	if id != "" && (s.clients[id] == nil || s.clients[id].results == nil) {
		return errors.New("owner must be connected")
	}
	s.owner = id
	return nil
}

// ? An empty client selects the current owner; tickets are local to that client.
func (s *Session) SubmitAPI(ctx context.Context, id string, call APICall) (uint64, error) {
	if call == nil {
		return 0, errors.New("action required")
	}
	raw, err := call.RawAPIAction()
	if err != nil {
		return 0, err
	}
	raw.Args = append(json.RawMessage(nil), raw.Args...)
	if raw.Target.IsZero() || raw.Method == "" {
		return 0, errors.New("target and method required")
	}
	s.mu.Lock()
	if s.state != 0 {
		s.mu.Unlock()
		return 0, ErrSessionClosing
	}
	if id == "" {
		id = s.owner
	}
	c := s.clients[id]
	if c == nil || c.results == nil || c.pending+len(c.results) >= ticketLimit {
		s.mu.Unlock()
		return 0, errors.New("client unavailable or ticket queue full")
	}
	c.pending++
	c.next++
	ticket := c.next
	s.mu.Unlock()
	go s.processRawAPIAction(ctx, id, c, ticket, raw)
	return ticket, nil
}

func (s *Session) processRawAPIAction(ctx context.Context, id string, c *client, ticket uint64, raw RawAPIAction) {
	value, err := s.CallBlockAPI(ctx, raw.Target, "", raw.Method, raw.Args)
	s.deliverAPIResult(id, c, TicketResult{ticket, value, err})
}

func (s *Session) deliverAPIResult(id string, c *client, result TicketResult) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.clients[id] != c {
		return
	}
	c.pending--
	if c.results == nil {
		c.queued = append(c.queued, result)
	} else {
		c.results <- result
	}
}

func (s *Session) CallBlockAPI(ctx context.Context, id apitypes.BlockID, creator, method string, args json.RawMessage) (any, error) {
	if id.IsZero() || method == "" {
		return nil, validationErrorf("target and method required")
	}
	return s.Action(ctx, id, func(ctx context.Context, _ *Session, b *Block) (any, error) {
		if creator != "" && b.CreatorName() != creator {
			return nil, &MethodNotFoundError{Method: method}
		}
		if receiver, ok := b.impl.(APIActionReceiver); ok {
			return receiver.CallAPI(ctx, method, args)
		}
		return nil, &MethodNotFoundError{Method: method}
	})
}
