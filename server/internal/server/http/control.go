package http

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/url"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"

	"github.com/rvabraham/spot/server/internal/localendpoint"
	"github.com/rvabraham/spot/server/internal/netapi/control"
	"github.com/rvabraham/spot/server/internal/server"
)

const ControlProtocol = "rex.control.v1"
const Revision = 31
const PreviewRevision = 57
const maxControlBytes = 1 << 20

func isLocalControl(ctx context.Context) bool {
	if p, ok := ctx.Value(fixturePrincipalKey{}).(fixturePrincipal); ok && (p.Kind == "anonymous" || p.Kind == "tailscale" || p.Kind == "paired") {
		return false
	}
	addr, _ := ctx.Value(http.LocalAddrContextKey).(net.Addr)
	return addr != nil && (addr.Network() == "unix" || addr.Network() == "pipe")
}

type ControlMessage struct {
	Type           string          `json:"type"`
	ID             string          `json:"id,omitempty"`
	Method         string          `json:"method,omitempty"`
	Protocol       string          `json:"protocol,omitempty"`
	APIRevision    *int            `json:"api_revision,omitempty"`
	APIMinRevision *int            `json:"api_min_revision,omitempty"`
	ReconnectToken string          `json:"reconnect_token,omitempty"`
	Client         *welcomeClient  `json:"client,omitempty"`
	ServerRevision *int            `json:"api_server_revision,omitempty"`
	Features       []string        `json:"features,omitempty"`
	Limits         map[string]int  `json:"limits,omitempty"`
	Seq            *uint64         `json:"seq,omitempty"`
	Payload        json.RawMessage `json:"payload,omitempty"`
	Error          *controlError   `json:"error,omitempty"`
}

type controlError = control.ResponseError

type controlEvent struct {
	Type    string          `json:"type"`
	Payload json.RawMessage `json:"payload"`
}

func sendControlEvent(send func(control.Event) error, seq uint64, kind string, payload json.RawMessage) error {
	raw, err := json.Marshal(controlEvent{kind, payload})
	if err != nil {
		return err
	}
	data, err := json.Marshal(ControlMessage{Type: "event", Payload: raw, Seq: &seq})
	if err != nil {
		return err
	}
	return send(control.Event{Data: data})
}

func newControlError(err error) *controlError {
	return control.ErrorForStatus(statusForError(err), err)
}

type welcomeClient struct {
	ID      string `json:"id"`
	Token   string `json:"reconnect_token"`
	Resumed bool   `json:"resumed,omitempty"`
}

type Method func(context.Context, json.RawMessage) (any, error)

// ? The control subset requires a caller-supplied authentication policy.
type Control struct {
	Authorize         func(*http.Request) bool
	OriginPatterns    []string
	FilterOrigins     func([]string) []string
	ObserveRequest    func(method string, elapsed time.Duration)
	ObserveOpen       func(context.Context)
	RevisionChanges   map[string]RevisionChange
	APIRevision       int
	Features          []string
	Methods           map[string]Method
	Registry          *Registry
	connectionContext func(context.Context, string) (context.Context, func(error), error)
	dataHandler       http.Handler
	log               *log.Logger
	api               *server.Server
	principal         func(*http.Request) server.StreamPrincipal
}

func (h Control) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	switch r.URL.Path {
	case "/api/control":
	case "/api/data":
		if h.dataHandler != nil {
			break
		}
		http.NotFound(w, r)
		return
	case "/api/help", "/llms.txt", "/llms.html":
		if h.Registry != nil {
			break
		}
		http.NotFound(w, r)
		return
	default:
		http.NotFound(w, r)
		return
	}
	if h.Authorize == nil || !h.Authorize(r) {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	switch r.URL.Path {
	case "/api/control", "/api/data":
		if !h.checkOrigin(w, r) {
			return
		}
		ctx, done := h.watchOrigin(r)
		defer done()
		r = r.WithContext(ctx)
		if r.URL.Path == "/api/control" {
			h.handleControl(w, r)
		} else {
			ctx := context.WithValue(r.Context(), verifiedOriginKey{}, true)
			if h.log != nil {
				ctx = context.WithValue(ctx, dataLoggerKey{}, h.log)
			}
			h.dataHandler.ServeHTTP(w, r.WithContext(ctx))
		}
	default:
		if r.Method != http.MethodGet {
			w.Header().Set("Allow", http.MethodGet)
			w.WriteHeader(http.StatusMethodNotAllowed)
			return
		}
		switch r.URL.Path {
		case "/api/help":
			h.Registry.serveHelp(w)
		case "/llms.txt":
			h.handleLLMSTxt(w)
		case "/llms.html":
			h.handleLLMSHTML(w)
		}
	}
}

func (h Control) handleControl(w http.ResponseWriter, r *http.Request) {
	if !isWebSocketUpgrade(r) {
		http.Error(w, "WebSocket required", http.StatusUpgradeRequired)
		return
	}
	conn, traffic, err := control.Accept(w, r, &websocket.AcceptOptions{Subprotocols: []string{ControlProtocol}, CompressionMode: websocket.CompressionNoContextTakeover, InsecureSkipVerify: true})
	if err != nil {
		return
	}
	err = control.ServeConn(r.Context(), conn, traffic, control.Config{
		Protocol: ControlProtocol, MaxMessageBytes: maxControlBytes,
		Initialize: func(ctx context.Context, data []byte) (context.Context, control.Welcome, error) {
			return h.initializeControl(ctx, r, data)
		},
	})
	logControlDrop(h.log, err)
}

func (h Control) initializeControl(ctx context.Context, r *http.Request, data []byte) (context.Context, control.Welcome, error) {
	revision := h.APIRevision
	if revision == 0 {
		revision = Revision
	}
	var hello ControlMessage
	if err := json.Unmarshal(data, &hello); err != nil || hello.Type != "hello" {
		return ctx, control.Welcome{}, control.InvalidHello()
	}
	if hello.APIRevision == nil {
		zero := 0
		hello.APIRevision = &zero
	}
	if *hello.APIRevision < 0 ||
		uint64(*hello.APIRevision) > uint64(^uint32(0)) ||
		(hello.APIMinRevision != nil && (*hello.APIMinRevision < 0 || *hello.APIMinRevision > *hello.APIRevision)) {
		return ctx, control.Welcome{}, control.InvalidHello()
	}
	if hello.APIMinRevision != nil && *hello.APIMinRevision > revision {
		return ctx, control.Welcome{}, &control.RefusedError{Reason: fmt.Sprintf(
			"no common API revision: server speaks 0 to %d, client needs %d to %d; update the server",
			revision, *hello.APIMinRevision, *hello.APIRevision)}
	}
	negotiated := min(*hello.APIRevision, revision)
	message := ControlMessage{Type: "welcome", Protocol: ControlProtocol, ServerRevision: &revision, Features: h.Features, Limits: map[string]int{"max_message_bytes": maxControlBytes}}
	welcome := control.Welcome{Open: h.ObserveOpen}
	var core *server.Stream
	if h.api != nil && h.principal != nil {
		connection, err := h.connectControl(ctx, r, hello)
		if err != nil {
			return ctx, welcome, &control.RefusedError{Reason: "control admission rejected"}
		}
		negotiated = int(connection.Revision())
		client := connection.WelcomeClient()
		message.Client = &welcomeClient{client.ID, base64.RawURLEncoding.EncodeToString(client.ReconnectToken[:]), client.Resumed}
		core = connection.Stream()
		welcome.Confirm = connection.ConfirmWelcome
	}
	if negotiated != 0 {
		message.APIRevision = &negotiated
	}
	if h.connectionContext != nil {
		var token string
		if core == nil {
			token = hello.ReconnectToken
		}
		var err error
		ctx, welcome.Close, err = h.connectionContext(ctx, token)
		if err != nil {
			return ctx, welcome, err
		}
	}
	scope, _ := ctx.Value(connectionKey{}).(*connectionScope)
	if scope != nil {
		scope.apiRevision = negotiated
		if message.Client == nil {
			message.Client = &welcomeClient{ID: scope.id, Token: scope.token, Resumed: scope.resumed}
		}
	}
	if negotiated == 0 {
		message.APIRevision = nil
	}
	var err error
	welcome.Data, err = json.Marshal(message)
	if err != nil {
		return ctx, welcome, err
	}
	var mu sync.Mutex
	var seq atomic.Uint64
	welcome.Ordered = func(method string) bool {
		// The fixture's connection scope is mutable; only its reply route is independent.
		if scope != nil || core != nil {
			return method != "client.reply"
		}
		return true
	}
	welcome.Dispatch = func(ctx context.Context, request control.Request) (control.Response, error) {
		scopeMutation := scope != nil && request.Method != "client.reply" && request.Method != "client.perform"
		if scopeMutation {
			mu.Lock()
			defer mu.Unlock()
		}
		msg := ControlMessage{Type: request.Type, ID: request.ID, Method: request.Method, Payload: request.Payload}
		reply := ControlMessage{Type: "response", ID: request.ID}
		start := time.Now()
		value, err := h.dispatch(ctx, msg, negotiated, core)
		h.controlObserver(msg, start, err)
		if h.ObserveRequest != nil {
			h.ObserveRequest(request.Method, time.Since(start))
		}
		if err == nil {
			if scopeMutation {
				scope.focus.Record(scope.attached, request.Method != "focus_history.reverse")
			}
			reply.Payload, err = json.Marshal(value)
		}
		if err != nil {
			reply.Error = newControlError(err)
		}
		var replySeq uint64
		switch {
		case core != nil:
			replySeq = core.LastEventSequence()
		case scope != nil:
			replySeq = seq.Load()
		}
		reply.Seq = &replySeq
		raw, err := json.Marshal(reply)
		response := control.Response{Data: raw}
		if stopped, ok := value.(stopResponse); ok {
			response.AfterWrite = func(ctx context.Context) { stopAfterReply(ctx, stopped.stop) }
		}
		return response, err
	}
	switch {
	case scope != nil:
		welcome.Events = func(ctx context.Context, send func(control.Event) error) error {
			emit := func(event server.Event) error {
				mu.Lock()
				receives := scope.receives(event)
				mu.Unlock()
				if !receives {
					return nil
				}
				return sendControlEvent(send, seq.Add(1), event.Kind, event.Payload)
			}
			events := scope.events
			for {
				select {
				case <-ctx.Done():
					return ctx.Err()
				case event, ok := <-events:
					if !ok {
						return io.EOF
					}
					if err := emit(event); err != nil {
						return err
					}
				case event := <-scope.perform:
					if event.ctx.Err() == nil {
						if err := sendControlEvent(send, seq.Add(1), "client_perform_requested", event.payload); err != nil {
							return err
						}
					}
				}
			}
		}
	case core != nil:
		welcome.Events = func(ctx context.Context, send func(control.Event) error) error {
			return core.Events(ctx, func(event server.Event) error {
				return sendControlEvent(send, event.Seq, event.Kind, event.Payload)
			})
		}
	}
	return ctx, welcome, nil
}

// ? The embedding caller provides an authenticated stable principal; the clean
// hello adapter uses an unpadded URL-safe token string.
func (h Control) connectControl(ctx context.Context, r *http.Request, hello ControlMessage) (*server.StreamConnection, error) {
	var input server.ControlHello
	input.APIRevision = uint32(*hello.APIRevision)
	if hello.APIMinRevision != nil {
		if *hello.APIMinRevision < 0 || *hello.APIMinRevision > *hello.APIRevision {
			return nil, errors.New("invalid revision range")
		}
		input.APIMinRevision = uint32(*hello.APIMinRevision)
	}
	if hello.ReconnectToken != "" {
		raw, err := base64.RawURLEncoding.DecodeString(hello.ReconnectToken)
		if err != nil || len(raw) != len(input.ReconnectToken) {
			return nil, errors.New("invalid reconnect token")
		}
		copy(input.ReconnectToken[:], raw)
	}
	principal := h.principal(r)
	principal.Local = isLocalControl(ctx)
	return h.api.ConnectStream(ctx, principal, input)
}

func readControl(ctx context.Context, conn *websocket.Conn) (ControlMessage, error) {
	var msg ControlMessage
	data, err := control.ReadText(ctx, conn)
	if err != nil {
		return msg, err
	}
	err = json.Unmarshal(data, &msg)
	return msg, err
}

func Call(ctx context.Context, url, method string, headers http.Header) (json.RawMessage, error) {
	return CallWithPayload(ctx, url, method, nil, headers)
}

func CallWithPayload(ctx context.Context, url, method string, payload json.RawMessage, headers http.Header) (json.RawMessage, error) {
	return CallAttached(ctx, url, "", method, payload, headers)
}

func CallAttached(ctx context.Context, url, session, method string, payload json.RawMessage, headers http.Header) (json.RawMessage, error) {
	client, err := OpenControl(ctx, url, headers)
	if err != nil {
		return nil, err
	}
	defer client.Close()
	return client.CallAttached(ctx, session, method, payload)
}

func (client *ControlClient) CallAttached(ctx context.Context, session, method string, payload json.RawMessage) (json.RawMessage, error) {
	if session != "" && method != "session.attach" {
		args, err := json.Marshal(map[string]string{"session_id": session})
		if err != nil {
			return nil, err
		}
		if _, err = client.Call(ctx, "session.attach", args); err != nil {
			return nil, err
		}
	}
	return client.Call(ctx, method, payload)
}

type ControlClient struct {
	conn       *websocket.Conn
	events     []ControlMessage
	writeLimit int
	features   []string
	cleanup    func()
}

func (c *ControlClient) HasFeature(feature string) bool { return slices.Contains(c.features, feature) }

type RequestTooLargeError struct {
	Size, Limit int
}

func (e *RequestTooLargeError) Error() string {
	return fmt.Sprintf("request is %d bytes; server accepts at most %d bytes", e.Size, e.Limit)
}

func OpenControl(ctx context.Context, url string, headers http.Header, revisions ...int) (*ControlClient, error) {
	options := &websocket.DialOptions{Subprotocols: []string{ControlProtocol}, HTTPHeader: headers, CompressionMode: websocket.CompressionNoContextTakeover}
	return openControl(ctx, url, options, revisions...)
}

func OpenTransportControl(ctx context.Context, endpoint string, transport *http.Client, cleanup func(), revisions ...int) (*ControlClient, error) {
	client, err := openControl(ctx, endpoint, &websocket.DialOptions{
		HTTPClient: transport, Subprotocols: []string{ControlProtocol},
		CompressionMode: websocket.CompressionNoContextTakeover,
	}, revisions...)
	if err != nil {
		cleanup()
		return nil, err
	}
	client.cleanup = cleanup
	return client, nil
}

func openControl(ctx context.Context, url string, options *websocket.DialOptions, revisions ...int) (*ControlClient, error) {
	conn, resp, err := websocket.Dial(ctx, url, options)
	if err != nil {
		if resp != nil && resp.Body != nil {
			defer resp.Body.Close()
			if resp.StatusCode == http.StatusForbidden && resp.Header.Get("Content-Type") == "application/json" {
				var refusal struct {
					Error string `json:"error"`
				}
				if json.NewDecoder(resp.Body).Decode(&refusal) == nil && refusal.Error != "" {
					return nil, &controlHandshakeRefusal{reason: refusal.Error, err: err}
				}
			}
		}
		return nil, err
	}
	ok := false
	defer func() {
		if !ok {
			_ = conn.CloseNow()
		}
	}()
	conn.SetReadLimit(maxControlBytes)
	if conn.Subprotocol() != ControlProtocol {
		return nil, errors.New("control subprotocol not negotiated")
	}
	revision := PreviewRevision
	if len(revisions) > 0 {
		revision = revisions[0]
	}
	if err := wsjson.Write(ctx, conn, ControlMessage{Type: "hello", APIRevision: &revision}); err != nil {
		return nil, controlHandshakeError(err)
	}
	welcome, err := readControl(ctx, conn)
	if err != nil {
		return nil, controlHandshakeError(err)
	}
	if welcome.Type != "welcome" || welcome.Protocol != ControlProtocol {
		return nil, errors.New("invalid welcome")
	}
	ok = true
	return &ControlClient{conn: conn, writeLimit: welcome.Limits["max_message_bytes"], features: welcome.Features}, nil
}

func controlHandshakeError(err error) error {
	var closeErr websocket.CloseError
	if errors.As(err, &closeErr) && closeErr.Code == websocket.StatusPolicyViolation {
		return &controlHandshakeRefusal{reason: closeErr.Reason, err: err}
	}
	return err
}

type controlHandshakeRefusal struct {
	reason string
	err    error
}

func (e *controlHandshakeRefusal) Error() string {
	return "Error: server refused the connection: " + e.reason
}

func (e *controlHandshakeRefusal) Unwrap() error { return e.err }

func CallUnix(ctx context.Context, socket, method string, payload json.RawMessage) (json.RawMessage, error) {
	return CallUnixAttached(ctx, socket, "", method, payload)
}

func CallUnixAttached(ctx context.Context, socket, session, method string, payload json.RawMessage) (json.RawMessage, error) {
	return CallLocalAttached(ctx, localendpoint.Endpoint{Network: "unix", Address: socket}, session, method, payload)
}

func CallLocalAttached(ctx context.Context, endpoint localendpoint.Endpoint, session, method string, payload json.RawMessage) (json.RawMessage, error) {
	client, err := OpenLocalControl(ctx, endpoint)
	if err != nil {
		return nil, err
	}
	defer client.Close()
	return client.CallAttached(ctx, session, method, payload)
}

func localHTTPClient(endpoint localendpoint.Endpoint) *http.Client {
	transport := &http.Transport{
		DisableKeepAlives: true,
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			return endpoint.Dial(ctx)
		},
	}
	return &http.Client{Transport: transport}
}

func OpenUnixControl(ctx context.Context, socket string, revisions ...int) (*ControlClient, error) {
	return OpenLocalControl(ctx, localendpoint.Endpoint{Network: "unix", Address: socket}, revisions...)
}

func OpenLocalControl(ctx context.Context, local localendpoint.Endpoint, revisions ...int) (*ControlClient, error) {
	endpoint := (&url.URL{Scheme: "ws", Host: "localhost", Path: "/api/control"}).String()
	return openControl(ctx, endpoint, &websocket.DialOptions{
		HTTPClient:      localHTTPClient(local),
		Subprotocols:    []string{ControlProtocol},
		CompressionMode: websocket.CompressionNoContextTakeover,
	}, revisions...)
}

func (c *ControlClient) Close() error {
	if c.cleanup != nil {
		defer c.cleanup()
	}
	return c.conn.Close(websocket.StatusNormalClosure, "")
}

// Call sends a request and waits for the response. Calls must not overlap.
func (c *ControlClient) Call(ctx context.Context, method string, payload json.RawMessage) (json.RawMessage, error) {
	return exchangeLimited(ctx, c.conn, "1", method, payload, c.writeLimit, func(event ControlMessage) {
		c.events = append(c.events, event)
	})
}

func (c *ControlClient) ReadEvent(ctx context.Context) (ControlMessage, error) {
	var ev ControlMessage
	var err error
	if len(c.events) > 0 {
		ev = c.events[0]
		c.events[0] = ControlMessage{}
		c.events = c.events[1:]
	} else {
		ev, err = readControl(ctx, c.conn)
	}
	if err != nil {
		return ev, err
	}
	if ev.Type != "event" {
		return ev, errors.New("expected control event")
	}
	if ev.Method == "" {
		var envelope controlEvent
		if err := json.Unmarshal(ev.Payload, &envelope); err != nil {
			return ev, err
		}
		ev.Method, ev.Payload = envelope.Type, envelope.Payload
	}
	return ev, nil
}

func exchange(ctx context.Context, conn *websocket.Conn, id, method string, payload json.RawMessage, onEvent ...func(ControlMessage)) (json.RawMessage, error) {
	return exchangeLimited(ctx, conn, id, method, payload, 0, onEvent...)
}

func exchangeLimited(ctx context.Context, conn *websocket.Conn, id, method string, payload json.RawMessage, writeLimit int, onEvent ...func(ControlMessage)) (json.RawMessage, error) {
	request := ControlMessage{Type: "request", ID: id, Method: method, Payload: payload}
	encoded, err := json.Marshal(request)
	if err != nil {
		return nil, err
	}
	if writeLimit > 0 && len(encoded) > writeLimit {
		return nil, &RequestTooLargeError{Size: len(encoded), Limit: writeLimit}
	}
	if err := conn.Write(ctx, websocket.MessageText, encoded); err != nil {
		return nil, err
	}
	for {
		reply, err := readControl(ctx, conn)
		if err != nil {
			return nil, err
		}
		if reply.Type == "event" {
			if len(onEvent) > 0 {
				onEvent[0](reply)
			}
			continue
		}
		if reply.ID != request.ID || reply.Type != "response" {
			return nil, errors.New("invalid response")
		}
		if reply.Error != nil {
			return nil, reply.Error
		}
		return reply.Payload, nil
	}
}
