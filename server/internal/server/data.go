package server

import (
	"context"
	"encoding/base64"
	"errors"
	"io"
	"regexp"
	"sync"
	"time"

	"github.com/rvabraham/spot/server/internal/session"
	"github.com/rvabraham/spot/server/sdk/apitypes"
)

const dataTicketTTL = time.Minute
const dataBytesProtocol = "rex.data.bytes.v1"

var dataRefPattern = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9:_./-]{0,127}$`)

type DataConnectInput struct {
	SessionID   apitypes.SessionID `json:"session_id"`
	BlockID     apitypes.BlockID   `json:"block_id"`
	DataRefID   string             `json:"data_ref_id"`
	Subprotocol string             `json:"subprotocol"`
}

type DataConnectOutput struct {
	Ticket          string `json:"ticket"`
	ExpiresInMillis int64  `json:"expires_in_ms"`
}

type dataChannelKey struct {
	owner   *Stream
	session apitypes.SessionID
	block   apitypes.BlockID
	ref     string
}

type dataTicket struct {
	key         dataChannelKey
	session     *session.Session
	subprotocol string
	expiresAt   time.Time
}

type dataAuthorizer struct {
	mu      sync.Mutex
	closed  bool
	tickets map[[16]byte]dataTicket
	active  map[dataChannelKey]*DataConnection
	tokens  map[[16]byte]*DataConnection
	ended   map[[16]byte]dataEndedToken
}

// ? The fixture supports only byte streams and uses a bounded ASCII reference.
func (s *Stream) dataConnect(in DataConnectInput) (DataConnectOutput, error) {
	if in.SessionID.IsZero() || in.BlockID.IsZero() || !dataRefPattern.MatchString(in.DataRefID) {
		return DataConnectOutput{}, errors.New("bad_request: session_id, block_id and valid data_ref_id are required")
	}
	if in.Subprotocol != "" && in.Subprotocol != dataBytesProtocol {
		return DataConnectOutput{}, errors.New("not_supported: fixture only supports rex.data.bytes.v1")
	}
	if !s.isAttached(in.SessionID) {
		return DataConnectOutput{}, s.sessionAccessError(in.SessionID)
	}
	sess, ok := s.server.sessions.Lookup(in.SessionID)
	if !ok {
		return DataConnectOutput{}, &SessionNotFoundError{SessionID: in.SessionID}
	}
	if err := sess.ValidateData(in.BlockID); err != nil {
		return DataConnectOutput{}, err
	}
	token, err := s.server.data.issue(dataTicket{
		key:     dataChannelKey{owner: s, session: in.SessionID, block: in.BlockID, ref: in.DataRefID},
		session: sess, subprotocol: in.Subprotocol, expiresAt: time.Now().Add(dataTicketTTL),
	})
	if err != nil {
		return DataConnectOutput{}, err
	}
	return DataConnectOutput{Ticket: base64.RawURLEncoding.EncodeToString(token[:]), ExpiresInMillis: dataTicketTTL.Milliseconds()}, nil
}

func (a *dataAuthorizer) issue(ticket dataTicket) ([16]byte, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.closed || !ticket.key.owner.available() {
		return [16]byte{}, errors.New("data service closed")
	}
	now := time.Now()
	for token, t := range a.tickets {
		if !now.Before(t.expiresAt) {
			delete(a.tickets, token)
		}
	}
	if len(a.tickets) >= 1024 {
		return [16]byte{}, errors.New("data ticket limit reached")
	}
	if a.tickets == nil {
		a.tickets = make(map[[16]byte]dataTicket)
	}
	token, err := a.secret()
	if err != nil {
		return token, err
	}
	a.tickets[token] = ticket
	return token, nil
}

type DataAdmissionError struct {
	Reason uint8
	cause  error
}

func (e *DataAdmissionError) Error() string { return e.cause.Error() }
func (e *DataAdmissionError) Unwrap() error { return e.cause }

func dataAdmissionReject(reason uint8, cause error) error {
	return &DataAdmissionError{Reason: reason, cause: cause}
}

func (s *Server) RedeemDataHello(identity ClientIdentity, local bool, token [16]byte, protocol string, input io.Reader) (*DataConnection, error) {
	return s.data.redeemHello(identity, local, token, protocol, input)
}

// ? Identity is supplied by the fixture transport; only confirmed attachments may open data channels.
func (a *dataAuthorizer) redeemHello(identity ClientIdentity, local bool, token [16]byte, protocol string, input io.Reader) (*DataConnection, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	ticket, ok := a.tickets[token]
	delete(a.tickets, token)
	if !ok || a.closed || !time.Now().Before(ticket.expiresAt) {
		return nil, dataAdmissionReject(1, errors.New("invalid data ticket"))
	}
	owner := ticket.key.owner
	if owner.principal.Identity != identity || owner.principal.Local != local || !owner.available() || !owner.isAttached(ticket.key.session) {
		return nil, dataAdmissionReject(1, errors.New("invalid data ticket"))
	}
	if protocol != dataBytesProtocol || ticket.subprotocol != "" && protocol != ticket.subprotocol {
		return nil, dataAdmissionReject(7, errors.New("data subprotocol mismatch"))
	}
	if a.active[ticket.key] != nil {
		return nil, dataAdmissionReject(6, errors.New("data channel already open"))
	}
	if err := ticket.session.ValidateData(ticket.key.block); err != nil {
		return nil, err
	}
	ctx, cancel := context.WithCancelCause(owner.ctx)
	c := &DataConnection{authorizer: a, ticket: ticket, ctx: ctx, cancel: cancel, done: make(chan struct{})}
	c.outReady = make(chan struct{})
	c.grace = owner.server.reconnectGrace
	c.canResume = input == nil && c.grace > 0
	c.newSinkLocked()
	if c.canResume {
		c.startGraceLocked()
	}
	c.input.cond.L = &c.input.mu
	c.input.attach(input)
	if a.active == nil {
		a.active = make(map[dataChannelKey]*DataConnection)
	}
	a.active[ticket.key] = c
	return c, nil
}

func (a *dataAuthorizer) releaseConnection(c *DataConnection) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.active[c.ticket.key] == c {
		delete(a.active, c.ticket.key)
	}
	for token, conn := range a.tokens {
		if conn == c {
			delete(a.tokens, token)
			a.rememberEndedToken(token, c)
		}
	}
}

func (a *dataAuthorizer) releaseClient(owner *Stream) {
	a.mu.Lock()
	for token, t := range a.tickets {
		if t.key.owner == owner {
			delete(a.tickets, token)
		}
	}
	var closing []*DataConnection
	for key, c := range a.active {
		if key.owner == owner {
			closing = append(closing, c)
		}
	}
	a.mu.Unlock()
	for _, c := range closing {
		c.Close()
	}
}

func (a *dataAuthorizer) close() {
	a.mu.Lock()
	a.closed = true
	clear(a.tickets)
	var closing []*DataConnection
	for _, c := range a.active {
		closing = append(closing, c)
	}
	a.mu.Unlock()
	for _, c := range closing {
		c.Close()
	}
}

type DataConnection struct {
	authorizer *dataAuthorizer
	ticket     dataTicket
	ctx        context.Context
	cancel     context.CancelCauseFunc
	done       chan struct{}
	input      dataInbound
	mu         sync.Mutex
	started    bool
	finished   bool
	err        error
	sink       *DataSink
	outReady   chan struct{}
	outMu      sync.Mutex
	welcome    DataWelcome
	replay     []byte
	sent       uint64
	canResume  bool
	grace      time.Duration
	graceTimer *time.Timer
	graceGen   uint64
}

func (c *DataConnection) String() string        { return "DataConnection" }
func (c *DataConnection) GoString() string      { return c.String() }
func (c *DataConnection) Done() <-chan struct{} { return c.done }
func (c *DataConnection) Err() error {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.err
}

func (c *DataConnection) Serve(writer io.Writer) error {
	if err := c.attach(writer); err != nil {
		return err
	}
	<-c.Done()
	return c.Err()
}

func (c *DataConnection) Attach(writer io.Writer) {
	_ = c.attach(writer)
}

func (c *DataConnection) attach(writer io.Writer) error {
	c.mu.Lock()
	sink := c.sink
	c.mu.Unlock()
	if sink == nil {
		return errors.New("data channel cannot be attached")
	}
	return sink.Attach(writer)
}

func (c *DataConnection) run() {
	err := c.ticket.session.ServeData(c.ctx, c.ticket.key.block, c.ticket.key.ref, func(context.Context) io.ReadWriter {
		return dataProviderStream{connection: c, writer: &dataSinkWriter{connection: c}}
	})
	c.finish(serveDataErr(c.ctx, err))
}

func serveDataErr(ctx context.Context, err error) error {
	if ctx.Err() != nil {
		return context.Cause(ctx)
	}
	if errors.Is(err, io.EOF) {
		return nil
	}
	return err
}

func (c *DataConnection) Close()                     { c.CloseWithCause(context.Canceled) }
func (c *DataConnection) CloseWithCause(cause error) { c.abort(cause) }
func (c *DataConnection) abort(cause error) {
	if cause == nil {
		cause = context.Canceled
	}
	c.finish(cause)
}

// ? Clean connections complete when the provider returns or the owner closes.
func (c *DataConnection) finish(err error) {
	c.mu.Lock()
	if c.finished {
		c.mu.Unlock()
		return
	}
	c.finished, c.err = true, err
	c.detachSinkLocked()
	if c.graceTimer != nil {
		c.graceTimer.Stop()
	}
	c.mu.Unlock()
	c.cancel(err)
	c.input.closeRead()
	c.authorizer.releaseConnection(c)
	close(c.done)
}

type dataProviderStream struct {
	connection *DataConnection
	writer     io.Writer
}

func (s dataProviderStream) Read(p []byte) (int, error) { return s.connection.input.Read(p) }
func (s dataProviderStream) CancelRead(err error) {
	if err != nil {
		s.connection.input.fail(err)
	}
	s.connection.input.closeRead()
}
func (s dataProviderStream) CloseRead() error { s.connection.input.closeRead(); return nil }

func (s dataProviderStream) CloseWrite() error {
	if w, ok := s.writer.(interface{ CloseWrite() error }); ok {
		return w.CloseWrite()
	}
	return nil
}

func (s dataProviderStream) Write(p []byte) (int, error) {
	if err := s.connection.ctx.Err(); err != nil {
		return 0, context.Cause(s.connection.ctx)
	}
	return s.writer.Write(p)
}
