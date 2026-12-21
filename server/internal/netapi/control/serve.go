package control

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"sync"
	"sync/atomic"
	"time"

	"github.com/coder/websocket"

	"github.com/rvabraham/spot/server/internal/netapi"
)

const (
	handshakeTimeout  = 5 * time.Second
	writeTimeout      = 5 * time.Second
	keepaliveInterval = 30 * time.Second
	keepaliveTimeout  = 5 * time.Second
)

type outgoingMessage struct {
	Response
	id string
}

type server struct {
	conn      *websocket.Conn
	traffic   *Traffic
	d         dispatcher
	inflight  inflightRequests
	activity  connActivity
	confirm   func()
	confirmed chan struct{}
}

func ServeConn(ctx context.Context, conn *websocket.Conn, traffic *Traffic, config Config) (result error) {
	defer conn.CloseNow()
	ctx, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)
	conn.SetReadLimit(int64(config.MaxMessageBytes))
	ctx, welcome, err := handshake(ctx, conn, config)
	if welcome.Close != nil {
		defer func() { welcome.Close(result) }()
	}
	if err == nil {
		s := server{
			conn: conn, traffic: traffic, d: newDispatcher(welcome),
			activity: connActivity{traffic: traffic},
			inflight: inflightRequests{
				maxCount: 512, maxBytes: 8 << 20,
				wake: make(chan struct{}, 1),
			},
		}
		if welcome.Confirm != nil {
			s.confirmed = make(chan struct{})
			s.confirm = sync.OnceFunc(func() {
				welcome.Confirm()
				close(s.confirmed)
			})
		}
		return s.serve(ctx, cancel, config.MaxMessageBytes)
	}
	var closeErr webSocketCloseError
	if errors.As(err, &closeErr) {
		_ = conn.Close(closeErr.WebSocketCloseStatus(), closeErr.WebSocketCloseReason())
	}
	return err
}

func handshake(ctx context.Context, conn *websocket.Conn, config Config) (context.Context, Welcome, error) {
	if conn.Subprotocol() != config.Protocol {
		return ctx, Welcome{}, &ProtocolError{message: "control subprotocol required", reason: "control subprotocol required"}
	}
	probe, cancel := context.WithTimeout(ctx, handshakeTimeout)
	defer cancel()
	data, err := ReadText(probe, conn)
	if err != nil {
		return ctx, Welcome{}, err
	}
	ctx, welcome, err := config.Initialize(ctx, data)
	if err != nil {
		return ctx, welcome, err
	}
	if err := writeMessage(ctx, conn, welcome.Data); err != nil {
		return ctx, welcome, err
	}
	if welcome.Open != nil {
		welcome.Open(ctx)
	}
	return ctx, welcome, nil
}

func (s *server) serve(ctx context.Context, cancel context.CancelCauseFunc, limit int) error {
	out := make(chan outgoingMessage, 32)
	ordered := make(chan Request, 64)
	var background, requests sync.WaitGroup
	var shutdownOnce sync.Once
	shutdown := func(err error) {
		shutdownOnce.Do(func() { s.shutdown(cancel, err) })
	}
	run := func(fn func() error) {
		background.Add(1)
		go func() {
			defer background.Done()
			if err := fn(); err != nil {
				shutdown(err)
			}
		}()
	}
	run(func() error { return s.writeMessages(ctx, out) })
	s.startOrderedExecutor(ctx, run, ordered, out, shutdown)
	run(func() error { return s.pingPeer(ctx) })
	if s.confirm != nil {
		run(func() error { return s.pingAfterWelcome(ctx) })
	}
	if s.d.Events != nil {
		run(func() error {
			err := s.d.Events(ctx, func(event Event) error {
				if len(event.Data) > limit {
					return newEventTooLargeError(event.Data)
				}
				return enqueueMessage(ctx, out, outgoingMessage{Response: Response{Data: event.Data}})
			})
			if err == nil {
				err = io.EOF
			}
			return &eventSourceError{err}
		})
	}
	readErr := s.readRequests(ctx, shutdown, ordered, out, &requests)
	shutdown(readErr)
	background.Wait()
	requests.Wait()
	return preferPeerClose(context.Cause(ctx), readErr)
}

func preferPeerClose(err, readErr error) error {
	switch websocket.CloseStatus(readErr) {
	case -1, websocket.StatusAbnormalClosure:
		return err
	default:
		if errors.Is(err, context.Canceled) || errors.Is(err, net.ErrClosed) {
			return readErr
		}
		return err
	}
}

func (s *server) readRequests(ctx context.Context, shutdown func(error), ordered chan<- Request, out chan<- outgoingMessage, workers *sync.WaitGroup) error {
	defer close(ordered)
	for {
		data, err := ReadText(ctx, s.conn)
		if err != nil {
			return markIdleHangup(err, &s.inflight)
		}
		s.activity.reads.Add(1)
		request, err := decodeRequest(data)
		if err != nil {
			return err
		}
		if s.confirm != nil {
			s.confirm()
		}
		reserved, over := s.inflight.reserve(request.ID, len(data), true)
		if !reserved {
			return &ProtocolError{message: "control request id is already in flight"}
		}
		if s.d.Ordered == nil || s.d.Ordered(request.Method) {
			select {
			case ordered <- request:
			case <-ctx.Done():
				return ctx.Err()
			}
		} else {
			workers.Add(1)
			go func() {
				defer workers.Done()
				if err := s.handleRequestAsync(ctx, out, request); err != nil {
					shutdown(err)
				}
			}()
		}
		if over {
			if err := waitForRoom(ctx, &s.inflight); err != nil {
				return err
			}
		}
	}
}

func (s *server) shutdown(cancel context.CancelCauseFunc, err error) {
	var closeErr webSocketCloseError
	if errors.As(err, &closeErr) {
		_ = s.conn.Close(closeErr.WebSocketCloseStatus(), closeErr.WebSocketCloseReason())
	}
	cancel(err)
}

func waitForRoom(ctx context.Context, requests *inflightRequests) error {
	for !requests.hasRoom() {
		select {
		case <-requests.wake:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	return nil
}

type orderedExecutor struct {
	s        *server
	out      chan<- outgoingMessage
	shutdown func(error)
	active   sync.WaitGroup
}

func ReleaseOrderedTurn(ctx context.Context) {
	netapi.ReleaseOrderedTurn(ctx)
}

func (s *server) startOrderedExecutor(ctx context.Context, run func(func() error), queue <-chan Request, out chan<- outgoingMessage, shutdown func(error)) {
	executor := orderedExecutor{s: s, out: out, shutdown: shutdown}
	run(func() error { return executor.run(ctx, queue) })
}

func (o *orderedExecutor) run(ctx context.Context, queue <-chan Request) error {
	defer o.active.Wait()
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case request, ok := <-queue:
			if !ok {
				return nil
			}
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-o.handOff(ctx, request):
			}
		}
	}
}

func (o *orderedExecutor) handOff(ctx context.Context, request Request) <-chan struct{} {
	released := make(chan struct{})
	ctx, turn := netapi.WithOrderedTurn(ctx, request.ID, "", func(*netapi.OrderedTurn) { close(released) })
	o.active.Add(1)
	go func() {
		defer o.active.Done()
		defer func() {
			if !turn.Finish() {
				close(released)
			}
		}()
		if err := o.s.handleRequestAsync(ctx, o.out, request); err != nil {
			o.shutdown(err)
		}
	}()
	return released
}

func (s *server) handleRequestAsync(ctx context.Context, out chan<- outgoingMessage, req Request) error {
	tracked := &netapi.Request{Method: req.Method, Args: req.Payload, ID: req.ID,
		WaitTracker: netapi.WaitTracker{StartWait: s.inflight.StartWait, EndWait: s.inflight.EndWait}}
	ctx = context.WithValue(ctx, requestWaitKey{}, tracked)
	response, err := s.d.handleRequest(ctx, req)
	if err != nil {
		return err
	}
	s.inflight.holdResponse(req.ID, len(response.Data))
	return enqueueMessage(ctx, out, outgoingMessage{Response: response, id: req.ID})
}

type requestWaitKey struct{}

func StartWait(ctx context.Context) func() {
	if req, ok := ctx.Value(requestWaitKey{}).(*netapi.Request); ok {
		return req.StartWait()
	}
	return func() {}
}

func enqueueMessage(ctx context.Context, out chan<- outgoingMessage, message outgoingMessage) error {
	select {
	case out <- message:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (s *server) writeMessages(ctx context.Context, out <-chan outgoingMessage) error {
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case message := <-out:
			if message.id != "" {
				s.inflight.release(message.id)
			}
			err := s.writeResponse(ctx, message.Data)
			if message.AfterWrite != nil {
				message.AfterWrite(ctx)
			}
			if err != nil {
				return err
			}
		}
	}
}

func (s *server) writeResponse(ctx context.Context, data []byte) error {
	if s.traffic != nil && s.traffic.gate != nil {
		gate := s.traffic.gate
		if !gate.startMessage(ctx) {
			return ctx.Err()
		}
		defer gate.finishMessage()
	}
	if err := writeMessage(ctx, s.conn, data); err != nil {
		return err
	}
	s.activity.writes.Add(1)
	return nil
}

func writeMessage(ctx context.Context, conn *websocket.Conn, data []byte) error {
	ctx, cancel := context.WithTimeout(ctx, writeTimeout)
	defer cancel()
	return conn.Write(ctx, websocket.MessageText, data)
}

func (s *server) pingPeer(ctx context.Context) error {
	ticker := time.NewTicker(keepaliveInterval)
	defer ticker.Stop()
	var peer pinger = &slowPeerPinger{peer: s.conn, activity: &s.activity}
	if s.confirm != nil {
		peer = confirmingPinger{peer: peer, confirm: s.confirm}
	}
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-ticker.C:
			if !s.inflight.hasRoom() {
				continue
			}
			probe, cancel := context.WithTimeout(ctx, keepaliveTimeout)
			err := peer.Ping(probe)
			cancel()
			if err != nil {
				return &peerLostError{fmt.Errorf("%w (connection=%v requests=%v)", err, s.activity.details(), s.inflight.details())}
			}
		}
	}
}

func (s *server) pingAfterWelcome(ctx context.Context) error {
	probe, cancel := context.WithTimeout(ctx, keepaliveTimeout)
	defer cancel()
	select {
	case <-s.confirmed:
		return nil
	default:
	}
	p := confirmingPinger{peer: s.conn, confirm: s.confirm}
	_ = (&slowPeerPinger{peer: p, activity: &s.activity}).Ping(probe)
	return nil
}

type pinger interface{ Ping(context.Context) error }

type confirmingPinger struct {
	peer    pinger
	confirm func()
}

func (p confirmingPinger) Ping(ctx context.Context) error {
	if err := p.peer.Ping(ctx); err != nil {
		return err
	}
	p.confirm()
	return nil
}

type connActivity struct {
	traffic       *Traffic
	reads, writes atomic.Uint64
}

func (a *connActivity) details() map[string]any {
	result := map[string]any{"messages_read": a.reads.Load(), "messages_written": a.writes.Load()}
	if a.traffic != nil {
		result["bytes_received"] = a.traffic.receivedBytes.Load()
		result["bytes_sent"] = a.traffic.w.sent.Load()
		if a.traffic.gate != nil {
			a.traffic.gate.mu.Lock()
			result["write_in_progress"] = a.traffic.gate.writing
			a.traffic.gate.mu.Unlock()
		}
	}
	return result
}

type slowPeerPinger struct {
	peer     pinger
	activity *connActivity
}

func (p *slowPeerPinger) Ping(ctx context.Context) error {
	read, written := p.activity.reads.Load(), p.activity.writes.Load()
	if t := p.activity.traffic; t != nil && t.gate != nil {
		if !t.gate.lockPing(ctx) {
			return ctx.Err()
		}
		defer t.gate.unlockPing()
	}
	err := p.peer.Ping(ctx)
	if err != nil && (read != p.activity.reads.Load() || written != p.activity.writes.Load()) {
		return nil
	}
	return err
}

type webSocketCloseError interface {
	error
	WebSocketCloseStatus() websocket.StatusCode
	WebSocketCloseReason() string
}

type eventSourceError struct{ err error }

func (e *eventSourceError) Error() string { return e.err.Error() }
func (e *eventSourceError) Unwrap() error { return e.err }
func (e *eventSourceError) WebSocketCloseStatus() websocket.StatusCode {
	if cause, ok := e.err.(interface{ WebSocketCloseStatus() websocket.StatusCode }); ok {
		return cause.WebSocketCloseStatus()
	}
	return websocket.StatusPolicyViolation
}
func (e *eventSourceError) WebSocketCloseReason() string {
	if cause, ok := e.err.(interface{ WebSocketCloseReason() string }); ok {
		return cause.WebSocketCloseReason()
	}
	return "event source failed"
}

type peerLostError struct{ err error }

func (e *peerLostError) Error() string                            { return "control connection: " + e.err.Error() }
func (e *peerLostError) Unwrap() error                            { return e.err }
func (*peerLostError) WebSocketCloseStatus() websocket.StatusCode { return websocket.StatusGoingAway }
func (*peerLostError) WebSocketCloseReason() string               { return "keepalive timeout" }

type idleHangupError struct{ err error }

func (e *idleHangupError) Error() string { return e.err.Error() }
func (e *idleHangupError) Unwrap() error { return e.err }

func markIdleHangup(err error, inflight *inflightRequests) error {
	if inflight.empty() && IsConnectionLost(err) {
		return &idleHangupError{err}
	}
	return err
}

func IsConnectionLost(err error) bool {
	if err == nil {
		return false
	}
	var peer *peerLostError
	if errors.As(err, &peer) {
		return true
	}
	var closeErr webSocketCloseError
	return !errors.As(err, &closeErr) && websocket.CloseStatus(err) == -1 &&
		!errors.Is(err, context.Canceled) &&
		(errors.Is(err, io.EOF) || errors.Is(err, net.ErrClosed) || errors.Is(err, io.ErrUnexpectedEOF))
}

type eventTooLargeError struct {
	size                                                                         int
	eventType, sessionID, sessionEventType, blockID, creatorName, blockEventName string
}

func newEventTooLargeError(data []byte) *eventTooLargeError {
	var event struct {
		Payload struct {
			Type    string `json:"type"`
			Payload struct {
				SessionID string `json:"session_id"`
				Event     struct {
					Type    string `json:"type"`
					Payload struct {
						BlockID     string `json:"block_id"`
						CreatorName string `json:"creator_name"`
						Name        string `json:"name"`
					} `json:"payload"`
				} `json:"event"`
			} `json:"payload"`
		} `json:"payload"`
	}
	_ = json.Unmarshal(data, &event)
	payload := event.Payload.Payload
	block := payload.Event.Payload
	return &eventTooLargeError{len(data), event.Payload.Type, payload.SessionID, payload.Event.Type, block.BlockID, block.CreatorName, block.Name}
}
func (e *eventTooLargeError) Error() string {
	return fmt.Sprintf("control event too large (%d bytes): event=%q session_id=%q session_event=%q block_id=%q creator=%q block_event=%q",
		e.size, e.eventType, e.sessionID, e.sessionEventType, e.blockID, e.creatorName, e.blockEventName)
}
func (*eventTooLargeError) WebSocketCloseStatus() websocket.StatusCode {
	return websocket.StatusMessageTooBig
}
func (*eventTooLargeError) WebSocketCloseReason() string { return "event exceeds message limit" }
