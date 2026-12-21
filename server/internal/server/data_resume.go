package server

import (
	"context"
	"crypto/rand"
	"errors"
	"io"
	"time"
)

const dataReplayLimit = 1 << 20

type DataWelcome struct {
	Secret [16]byte
	Nonce  [8]byte
	Grace  time.Duration
}

type dataEndedToken struct {
	identity ClientIdentity
	local    bool
	expires  time.Time
}

func (a *dataAuthorizer) secret() ([16]byte, error) {
	for {
		var token [16]byte
		if _, err := rand.Read(token[:]); err != nil {
			return token, err
		}
		if _, ok := a.tickets[token]; !ok && a.tokens[token] == nil {
			if _, ended := a.ended[token]; !ended {
				return token, nil
			}
		}
	}
}

func (a *dataAuthorizer) nonce() ([8]byte, error) {
	var nonce [8]byte
	_, err := rand.Read(nonce[:])
	return nonce, err
}

func (a *dataAuthorizer) rememberEndedToken(token [16]byte, c *DataConnection) {
	now := time.Now()
	for key, value := range a.ended {
		if !now.Before(value.expires) {
			delete(a.ended, key)
		}
	}
	if len(a.ended) >= 1024 {
		return
	}
	if a.ended == nil {
		a.ended = make(map[[16]byte]dataEndedToken)
	}
	p := c.ticket.key.owner.principal
	a.ended[token] = dataEndedToken{p.Identity, p.Local, now.Add(c.grace)}
}

func (a *dataAuthorizer) endedTokenRejectLocked(identity ClientIdentity, local bool, token [16]byte) error {
	ended, ok := a.ended[token]
	if ok && ended.identity == identity && ended.local == local && time.Now().Before(ended.expires) {
		return dataAdmissionReject(6, errors.New("data channel ended"))
	}
	return dataAdmissionReject(1, errors.New("invalid reconnect token"))
}

func (s *Server) RedeemDataResume(identity ClientIdentity, local bool, token [16]byte, protocol string, offset uint64) (*DataSink, error) {
	return s.data.redeemResume(identity, local, token, protocol, offset)
}

// ? The fixture retains a bounded output window and does not resume input streams.
func (a *dataAuthorizer) redeemResume(identity ClientIdentity, local bool, token [16]byte, protocol string, offset uint64) (*DataSink, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	c := a.tokens[token]
	if a.closed || c == nil {
		return nil, a.endedTokenRejectLocked(identity, local, token)
	}
	owner := c.ticket.key.owner
	if owner.principal.Identity != identity || owner.principal.Local != local || owner.isClosed() || !owner.isAttached(c.ticket.key.session) {
		return nil, dataAdmissionReject(1, errors.New("invalid reconnect token"))
	}
	if protocol != dataBytesProtocol {
		return nil, dataAdmissionReject(7, errors.New("data subprotocol mismatch"))
	}
	if err := c.ticket.session.ValidateData(c.ticket.key.block); err != nil {
		return nil, err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.finished || !c.canResume || c.sink != nil || c.graceTimer == nil || offset > c.sent || c.sent-offset > uint64(len(c.replay)) {
		return nil, dataAdmissionReject(6, errors.New("data resume unavailable at this offset"))
	}
	if !c.graceTimer.Stop() {
		return nil, dataAdmissionReject(1, errors.New("expired reconnect token"))
	}
	c.graceTimer = nil
	delete(a.tokens, token)
	sink := c.newSinkLocked()
	sink.offset = offset
	c.startGraceLocked()
	return sink, nil
}

func (c *DataConnection) Welcome() DataWelcome {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.welcome
}

func (c *DataConnection) Sink() *DataSink {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.sink
}

func (c *DataConnection) newSinkLocked() *DataSink {
	sink := &DataSink{connection: c, done: make(chan struct{})}
	c.sink = sink
	c.welcome = DataWelcome{}
	return sink
}

func (c *DataConnection) detachSinkLocked() {
	if c.sink != nil {
		close(c.sink.done)
		c.sink = nil
	}
}

func (c *DataConnection) startGraceLocked() {
	if c.graceTimer != nil {
		c.graceTimer.Stop()
	}
	c.graceGen++
	generation := c.graceGen
	c.graceTimer = time.AfterFunc(c.grace, func() { c.graceExpired(generation) })
}

func (c *DataConnection) graceExpired(generation uint64) {
	c.mu.Lock()
	if c.finished || c.graceGen != generation || c.graceTimer == nil {
		c.mu.Unlock()
		return
	}
	c.canResume = false
	c.mu.Unlock()
	c.cancelIfDetached()
}

func (c *DataConnection) cancelIfDetached() {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.sink == nil || c.sink.writer == nil {
		c.cancel(context.DeadlineExceeded)
		go c.finish(context.DeadlineExceeded)
	}
}

type DataSink struct {
	connection *DataConnection
	done       chan struct{}
	writer     io.Writer
	offset     uint64
	welcome    DataWelcome
}

func (s *DataSink) Connection() *DataConnection { return s.connection }
func (s *DataSink) Done() <-chan struct{}       { return s.done }
func (s *DataSink) String() string              { return "DataSink" }
func (s *DataSink) GoString() string            { return s.String() }

func (s *DataSink) Welcome() DataWelcome {
	c := s.connection
	c.mu.Lock()
	defer c.mu.Unlock()
	return s.welcome
}

// PrepareWelcome allocates the inert token; only ConfirmWelcome publishes it.
func (s *DataSink) PrepareWelcome() (DataWelcome, error) {
	c := s.connection
	a := c.authorizer
	a.mu.Lock()
	defer a.mu.Unlock()
	c.mu.Lock()
	defer c.mu.Unlock()
	if a.closed || c.finished || c.sink != s {
		return DataWelcome{}, io.ErrClosedPipe
	}
	if !c.canResume || s.welcome.Secret != ([16]byte{}) {
		return s.welcome, nil
	}
	token, err := a.secret()
	if err != nil {
		return DataWelcome{}, err
	}
	nonce, err := a.nonce()
	if err != nil {
		return DataWelcome{}, err
	}
	s.welcome = DataWelcome{token, nonce, c.grace}
	c.welcome = s.welcome
	return s.welcome, nil
}

func (s *DataSink) ConfirmWelcome() {
	c := s.connection
	a := c.authorizer
	a.mu.Lock()
	defer a.mu.Unlock()
	c.mu.Lock()
	defer c.mu.Unlock()
	token := s.welcome.Secret
	if a.closed || c.finished || c.sink != s || token == ([16]byte{}) || a.tokens[token] != nil {
		return
	}
	if a.tokens == nil {
		a.tokens = make(map[[16]byte]*DataConnection)
	}
	a.tokens[token] = c
}

func (s *DataSink) Attach(writer io.Writer) error { return s.attach(writer) }

func (s *DataSink) attach(writer io.Writer) error {
	if writer == nil {
		return errors.New("data output writer is required")
	}
	c := s.connection
	c.outMu.Lock()
	defer c.outMu.Unlock()
	c.mu.Lock()
	if c.sink != s || c.finished || c.ctx.Err() != nil || s.writer != nil {
		c.mu.Unlock()
		return io.ErrClosedPipe
	}
	var replay []byte
	if c.started {
		if s.offset > c.sent || c.sent-s.offset > uint64(len(c.replay)) {
			c.mu.Unlock()
			return dataAdmissionReject(6, errors.New("data resume unavailable at this offset"))
		}
		replay = c.replay[uint64(len(c.replay))-(c.sent-s.offset):]
	}
	c.mu.Unlock()
	if len(replay) > 0 {
		n, err := writer.Write(replay)
		if err == nil && n != len(replay) {
			err = io.ErrShortWrite
		}
		if err != nil {
			s.Detach()
			return err
		}
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.sink != s || c.finished || c.ctx.Err() != nil {
		return io.ErrClosedPipe
	}
	s.writer = writer
	close(c.outReady)
	if c.graceTimer != nil {
		c.graceTimer.Stop()
		c.graceTimer = nil
	}
	if !c.started {
		c.started = true
		go c.run()
	}
	return nil
}

func (s *DataSink) Detach() {
	c := s.connection
	c.settle(s)
}

// ? Detach the current sink and preserve the retained replay window rather than using a native backlog writer.
func (c *DataConnection) settle(s *DataSink) {
	c.mu.Lock()
	if c.sink != s || c.finished {
		c.mu.Unlock()
		return
	}
	c.detachSinkLocked()
	if s.writer != nil {
		c.outReady = make(chan struct{})
	}
	if c.canResume {
		c.startGraceLocked()
		c.mu.Unlock()
		return
	}
	c.mu.Unlock()
	c.cancelIfDetached()
}

type dataSinkWriter struct{ connection *DataConnection }

func (w *dataSinkWriter) Write(p []byte) (int, error) {
	c := w.connection
	total := 0
	for {
		c.outMu.Lock()
		c.mu.Lock()
		if c.finished || c.ctx.Err() != nil {
			c.mu.Unlock()
			c.outMu.Unlock()
			return total, io.ErrClosedPipe
		}
		sink := c.sink
		if sink == nil || sink.writer == nil {
			ready := c.outReady
			c.mu.Unlock()
			c.outMu.Unlock()
			select {
			case <-ready:
				continue
			case <-c.ctx.Done():
				return total, context.Cause(c.ctx)
			}
		}
		c.mu.Unlock()
		n, err := sink.writer.Write(p)
		if err == nil && n != len(p) {
			err = io.ErrShortWrite
		}
		if n > 0 {
			c.mu.Lock()
			c.sent += uint64(n)
			if c.canResume {
				chunk := p[max(n-dataReplayLimit, 0):n]
				drop := max(0, len(c.replay)+len(chunk)-dataReplayLimit)
				c.replay = append(c.replay[:copy(c.replay, c.replay[drop:])], chunk...)
			}
			c.mu.Unlock()
		}
		c.outMu.Unlock()
		total += n
		if err != nil && n < len(p) {
			sink.Detach()
			c.mu.Lock()
			retry := c.canResume && !c.finished
			c.mu.Unlock()
			if retry {
				p = p[n:]
				continue
			}
		}
		return total, err
	}
}

func (w *dataSinkWriter) CloseWrite() error {
	c := w.connection
	c.outMu.Lock()
	defer c.outMu.Unlock()
	c.mu.Lock()
	sink := c.sink
	c.mu.Unlock()
	if sink != nil {
		if closer, ok := sink.writer.(interface{ CloseWrite() error }); ok {
			return closer.CloseWrite()
		}
	}
	return nil
}
