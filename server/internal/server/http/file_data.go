package http

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"sync"
	"time"

	"github.com/coder/websocket"
	"github.com/rvabraham/spot/server/blocks/filesystem"
	"github.com/rvabraham/spot/server/internal/localendpoint"
	"github.com/rvabraham/spot/server/internal/session"
	"github.com/rvabraham/spot/server/sdk/apitypes"
)

const BytesProtocol = "rex.data.bytes.v1"
const fileTicketTTL = 30 * time.Second
const maxDataFrame = 64 << 10

type dataTicket struct {
	owner, ref   string
	ttl          time.Duration
	expires      time.Time
	timer        *time.Timer
	cancel       func()
	transfer     func(context.Context, *dataStream) error
	download     func(context.Context, io.Writer) error
	ownerCtx     context.Context
	longLived    bool
	pluginStream bool
	terminal     func(context.Context, *websocket.Conn)
	protocol     string
}

type dataTickets struct {
	mu              sync.Mutex
	tickets         map[[16]byte]dataTicket
	resumes         map[[16]byte]*resumableDownload
	terminalResumes map[[16]byte]*terminalData
	closed          bool
}

func (s *SessionControl) connectionScope(ctx context.Context) (context.Context, func()) {
	s.mu.RLock()
	if s.closed {
		s.mu.RUnlock()
		return ctx, nil
	}
	ctx, cleanup := newConnectionScope(ctx)
	scope := ctx.Value(connectionKey{}).(*connectionScope)
	scope.data = &s.data
	scope.fixture = &s.fixture
	scope.config = &s.config
	scope.presentation = s.blockPresentation()
	scope.subscribe = s.events.SubscribeLive
	scope.publish = s.events.Publish
	scope.startEvents()
	scope.sessionExists = func(id apitypes.SessionID) bool { _, err := s.lookup(id); return err == nil }
	scope.fixture.addClient(ctx, scope)
	s.mu.RUnlock()
	for _, client := range scope.fixture.clientsFor(apitypes.SessionID{}, false) {
		if client.ID == scope.id {
			_, _ = s.events.Publish("client_joined", map[string]any{"client": client})
			break
		}
	}
	return ctx, func() {
		s.data.removeOwner(scope.id)
		for id := range scope.attached {
			s.publishSessionClientLost(id, scope.id)
		}
		cleanup()
		scope.fixture.removeClient(scope.id)
		_, _ = s.events.Publish("client_left", map[string]string{"client_id": scope.id})
		s.mu.Lock()
		s.maybeExitEmptyLocked()
		s.mu.Unlock()
	}
}

func (d *dataTickets) issue(ticket dataTicket) (string, error) {
	var key [16]byte
	if _, err := rand.Read(key[:]); err != nil {
		return "", err
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.closed {
		return "", errors.New("data service closed")
	}
	for _, existing := range d.tickets {
		if ticket.ref != "" && existing.owner == ticket.owner && existing.ref == ticket.ref {
			return "", errors.New("conflict: data ref already reserved")
		}
	}
	if d.tickets == nil {
		d.tickets = make(map[[16]byte]dataTicket)
	}
	ticket.expires = time.Now().Add(ticket.ttl)
	ticket.timer = time.AfterFunc(ticket.ttl, func() {
		if t, ok := d.take(key); ok {
			t.release()
		}
	})
	d.tickets[key] = ticket
	return base64.RawURLEncoding.EncodeToString(key[:]), nil
}

func (t dataTicket) release() {
	if t.cancel != nil {
		t.cancel()
	}
}

func (d *dataTickets) take(key [16]byte) (dataTicket, bool) {
	return d.takeForProtocol(key, "")
}

func (d *dataTickets) takeForProtocol(key [16]byte, protocol string) (dataTicket, bool) {
	d.mu.Lock()
	defer d.mu.Unlock()
	ticket, ok := d.tickets[key]
	if ok && protocol != "" {
		expected := ticket.protocol
		if expected == "" {
			expected = BytesProtocol
			if ticket.terminal != nil {
				expected = TerminalProtocol
			}
		}
		if protocol != expected {
			return dataTicket{}, false
		}
	}
	if ok {
		delete(d.tickets, key)
		ticket.timer.Stop()
	}
	return ticket, ok
}

func (d *dataTickets) removeOwner(owner string) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.removeLocked(owner)
}

func (d *dataTickets) removeLocked(owner string) {
	for key, ticket := range d.tickets {
		if owner == "" || ticket.owner == owner {
			delete(d.tickets, key)
			ticket.timer.Stop()
			ticket.release()
		}
	}
	for token, download := range d.resumes {
		if owner == "" || download.owner == owner {
			delete(d.resumes, token)
			download.cancel()
		}
	}
	for token, terminal := range d.terminalResumes {
		if owner == "" {
			delete(d.terminalResumes, token)
			terminal.cancel()
		}
	}
}

func (d *dataTickets) close() {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.closed = true
	d.removeLocked("")
}

// ? The fixture uses raw tar and bearer tickets.
func (d *dataTickets) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	d.handleData(w, r)
}

func (d *dataTickets) handleData(w http.ResponseWriter, r *http.Request) {
	if !isWebSocketUpgrade(r) {
		http.Error(w, "WebSocket required", http.StatusUpgradeRequired)
		return
	}
	verified, _ := r.Context().Value(verifiedOriginKey{}).(bool)
	conn, err := websocket.Accept(w, r, &websocket.AcceptOptions{
		Subprotocols:       []string{BytesProtocol, TerminalProtocol, MicrophoneProtocol, SpeakerProtocol, pluginBytesProtocol},
		InsecureSkipVerify: verified,
		CompressionMode:    websocket.CompressionNoContextTakeover,
	})
	if err != nil {
		return
	}
	socket := dataSocket{conn: conn}
	defer func() { socket.close() }()
	conn.SetReadLimit(maxDataFrame)
	if conn.Subprotocol() == "" {
		_ = conn.Close(websocket.StatusProtocolError, "data subprotocol required")
		return
	}
	if logger, ok := r.Context().Value(dataLoggerKey{}).(*log.Logger); ok {
		defer func() {
			if dataShouldLog(err) {
				logger.Print("data handshake failed")
			}
		}()
	}
	var hello dataHandshake
	hello, err = readDataHandshake(r.Context(), conn)
	if err != nil {
		socket.attachFailed()
		return
	}
	if hello.resume {
		if isAudioProtocol(conn.Subprotocol()) {
			_ = rejectDataHandshake(r.Context(), conn, 1, errors.New("audio cannot be resumed"))
			return
		}
		if conn.Subprotocol() == TerminalProtocol {
			d.resumeTerminal(r.Context(), conn, hello)
			return
		}
		d.resumeDownload(r.Context(), conn, hello)
		return
	}
	d.serveDataHello(r.Context(), &socket, hello)
}

func (d *dataTickets) serveDataHello(ctx context.Context, socket *dataSocket, hello dataHandshake) {
	conn := socket.conn
	ticket, ok := d.takeForProtocol(hello.token, conn.Subprotocol())
	if ok && time.Now().Before(ticket.expires) && ticket.terminal != nil {
		ticket.terminal(ctx, conn)
		return
	}
	if ok && time.Now().Before(ticket.expires) && ticket.download != nil {
		d.startDownload(ctx, conn, ticket)
		return
	}
	if ok {
		defer ticket.release()
	}
	if !ok || !time.Now().Before(ticket.expires) {
		_ = rejectDataHandshake(ctx, conn, 1, errors.New("invalid data ticket"))
		return
	}
	var welcome [32]byte
	welcome[0] = 0x81
	_, _ = rand.Read(welcome[1:17])
	_, _ = rand.Read(welcome[24:])
	if binary.LittleEndian.Uint64(welcome[24:]) == 0 {
		welcome[24] = 1
	}
	streamCtx, stop := context.WithCancel(ctx)
	if !ticket.longLived {
		stop()
		streamCtx, stop = context.WithTimeout(ctx, 2*time.Minute)
	}
	defer stop()
	if err := conn.Write(streamCtx, websocket.MessageBinary, welcome[:]); err != nil {
		return
	}
	d.serveDataSocket(streamCtx, socket, ticket, binary.LittleEndian.Uint64(welcome[24:]))
}

type dataStream struct {
	nonce  uint64
	ctx    context.Context
	conn   *websocket.Conn
	buffer []byte
	eof    bool
	reader *dataWebSocketReader
	writer *dataWebSocketWriter
}

type BytesClient struct {
	dataStream
	url        string
	headers    http.Header
	httpClient *http.Client
	token      [16]byte
	nonce      [8]byte
	grace      uint32
	consumed   uint64
}

func OpenBytes(ctx context.Context, url, ticket string, headers http.Header) (*BytesClient, error) {
	return openBytesTicket(ctx, url, ticket, headers, nil)
}

func OpenUnixBytes(ctx context.Context, socket, ticket string) (*BytesClient, error) {
	return OpenLocalBytes(ctx, localendpoint.Endpoint{Network: "unix", Address: socket}, ticket)
}

func OpenLocalBytes(ctx context.Context, endpoint localendpoint.Endpoint, ticket string) (*BytesClient, error) {
	return openBytesTicket(ctx, "ws://localhost/api/data", ticket, nil, localHTTPClient(endpoint))
}

func openBytesTicket(ctx context.Context, url, ticket string, headers http.Header, client *http.Client) (*BytesClient, error) {
	key, err := base64.RawURLEncoding.DecodeString(ticket)
	if err != nil || len(key) != 16 {
		return nil, errors.New("invalid data ticket format")
	}
	return openBytes(ctx, url, append([]byte{1}, key...), headers, client)
}

func openBytes(ctx context.Context, url string, hello []byte, headers http.Header, client *http.Client) (*BytesClient, error) {
	return openDataClient(ctx, url, hello, BytesProtocol, headers, client)
}

func openDataClient(ctx context.Context, url string, hello []byte, protocol string, headers http.Header, client *http.Client) (*BytesClient, error) {
	options := &websocket.DialOptions{Subprotocols: []string{protocol}, HTTPHeader: headers, HTTPClient: client}
	if isAudioProtocol(protocol) {
		options.CompressionMode = websocket.CompressionNoContextTakeover
	}
	conn, _, err := websocket.Dial(ctx, url, options)
	if err != nil {
		return nil, err
	}
	ok := false
	defer func() {
		if !ok {
			_ = conn.CloseNow()
		}
	}()
	conn.SetReadLimit(maxDataFrame)
	if conn.Subprotocol() != protocol {
		return nil, errors.New("data subprotocol not negotiated")
	}
	if err := conn.Write(ctx, websocket.MessageBinary, hello); err != nil {
		return nil, err
	}
	kind, welcome, err := conn.Read(ctx)
	if err != nil {
		return nil, err
	}
	if kind == websocket.MessageBinary && len(welcome) == 2 && welcome[0] == 0x82 {
		return nil, &dataRejectError{reason: rejectReason(welcome[1]), cause: errors.New("data ticket rejected")}
	}
	if kind != websocket.MessageBinary || len(welcome) != 32 || welcome[0] != 0x81 {
		return nil, errors.New("data ticket rejected or invalid welcome")
	}
	ok = true
	return &BytesClient{dataStream: dataStream{ctx: ctx, conn: conn}, url: url, headers: headers.Clone(), httpClient: client,
		token: [16]byte(welcome[1:17]), nonce: [8]byte(welcome[24:32]), grace: binary.LittleEndian.Uint32(welcome[20:24])}, nil
}

func (s *BytesClient) Read(p []byte) (int, error) {
	n, err := s.dataStream.Read(p)
	s.consumed += uint64(n)
	return n, err
}

func (s *BytesClient) ReadDownload(p []byte) (int, error) {
	n, err := s.Read(p)
	if n != 0 || err == nil || s.eof || s.grace == 0 || s.ctx.Err() != nil {
		return n, err
	}
	if status := websocket.CloseStatus(err); status != -1 && status != websocket.StatusAbnormalClosure {
		return n, err
	}
	var transportErr net.Error
	if !errors.Is(err, io.EOF) && !errors.Is(err, io.ErrUnexpectedEOF) && !errors.Is(err, net.ErrClosed) && !errors.As(err, &transportErr) {
		return n, err
	}
	retry, cancel := context.WithTimeout(s.ctx, time.Duration(s.grace)*time.Millisecond)
	defer cancel()
	for {
		resumeErr := s.resumeWithContexts(retry, s.ctx)
		if resumeErr == nil {
			return s.Read(p)
		}
		// ? The fixture returns reason 6 while the old connection is still active.
		var reject *dataRejectError
		if !errors.As(resumeErr, &reject) || reject.reason != 6 {
			return 0, fmt.Errorf("resume download: %w", resumeErr)
		}
		timer := time.NewTimer(20 * time.Millisecond)
		select {
		case <-retry.Done():
			timer.Stop()
			return 0, fmt.Errorf("resume download: %w", retry.Err())
		case <-timer.C:
		}
	}
}

// Resume replaces a disconnected download with a replay beginning at the last byte returned by Read.
func (s *BytesClient) Resume(ctx context.Context) error {
	return s.resumeWithContexts(ctx, ctx)
}

func (s *BytesClient) resumeWithContexts(handshakeCtx, streamCtx context.Context) error {
	if s.grace == 0 || s.eof {
		return errors.New("download cannot be resumed")
	}
	_ = s.conn.CloseNow()
	var frame [25]byte
	frame[0] = 2
	copy(frame[1:17], s.token[:])
	binary.LittleEndian.PutUint64(frame[17:], s.consumed)
	next, err := openBytes(handshakeCtx, s.url, frame[:], s.headers, s.httpClient)
	if err != nil {
		return err
	}
	if next.nonce != s.nonce || next.token == s.token {
		_ = next.Close()
		return errors.New("invalid resumed download welcome")
	}
	next.consumed = s.consumed
	next.ctx = streamCtx
	*s = *next
	return nil
}

func (s *BytesClient) CloseWrite() error { return s.conn.Write(s.ctx, websocket.MessageBinary, nil) }
func (s *BytesClient) Close() error {
	if s.eof {
		return s.conn.Close(websocket.StatusNormalClosure, "")
	}
	return s.conn.CloseNow()
}

func (s *dataStream) Read(p []byte) (int, error) {
	if s.reader != nil {
		return s.reader.Read(p)
	}
	if len(p) == 0 {
		return 0, nil
	}
	if s.eof {
		return 0, io.EOF
	}
	if len(s.buffer) == 0 {
		kind, b, err := s.conn.Read(s.ctx)
		if err != nil {
			return 0, err
		}
		if kind != websocket.MessageBinary {
			return 0, errors.New("data frame must be binary")
		}
		if len(b) == 0 {
			s.eof = true
			return 0, io.EOF
		}
		s.buffer = b
	}
	n := copy(p, s.buffer)
	s.buffer = s.buffer[n:]
	return n, nil
}

func (s *dataStream) Write(p []byte) (int, error) {
	if s.writer != nil {
		return s.writer.Write(p)
	}
	return (&dataWebSocketWriter{ctx: s.ctx, conn: s.conn}).Write(p)
}

func (s *dataStream) finishPluginOutput() error { return s.writer.CloseWrite() }

func (s *dataStream) pluginPeerDone() <-chan struct{} { return s.reader.done }

func (s *dataWebSocketWriter) Write(p []byte) (int, error) {
	written := 0
	for len(p) > 0 {
		n := min(len(p), maxDataFrame)
		if err := s.conn.Write(s.ctx, websocket.MessageBinary, p[:n]); err != nil {
			return written, err
		}
		s.writes.Add(1)
		written += n
		p = p[n:]
	}
	return written, nil
}

type filesystemBlock struct {
	filesystem.Block
	cwd string
}

// FilesystemCreator enables filesystem access explicitly on an authorized local fixture.
func FilesystemCreator(cwd string) session.Option {
	return session.WithCreator("com.superlogical.fs", func(ctx context.Context, record session.BlockRecord) (session.BlockImplementation, error) {
		opts := struct {
			WorkingDir string `json:"working_dir"`
		}{}
		if len(record.Options) != 0 {
			if err := json.Unmarshal(record.Options, &opts); err != nil {
				return nil, err
			}
		}
		if opts.WorkingDir == "" {
			opts.WorkingDir = cwd
		}
		return &filesystemBlock{cwd: opts.WorkingDir}, nil
	})
}

func (b *filesystemBlock) CallAPI(ctx context.Context, method string, args json.RawMessage) (any, error) {
	scope, _ := ctx.Value(connectionKey{}).(*connectionScope)
	if scope == nil || scope.data == nil {
		return nil, errors.New("data-capable control connection required")
	}
	switch method {
	case "drag":
		return decodeMethod(func(_ context.Context, in struct {
			At *blockDropPoint `json:"at"`
		}) (any, error) {
			return b.drag(ctx, in.At)
		})(ctx, args)
	case "drop":
		return b.drop(ctx, args)
	case "upload_begin":
		return decodeMethod(func(_ context.Context, req filesystem.UploadBeginReq) (any, error) {
			id, path, err := b.BeginUpload(b.cwd, req, fileTicketTTL)
			if err != nil {
				return nil, err
			}
			size := *req.Size
			key, err := b.issueTicket(scope, req.Ref, id, dataTicket{transfer: func(ctx context.Context, stream *dataStream) error {
				return b.Receive(ctx, id, stream, size)
			}})
			return struct {
				fileTicketResult
				Path string `json:"path"`
			}{fileTicketResult{key, fileTicketTTL.Milliseconds()}, path}, err
		})(ctx, args)
	case "download_begin":
		return decodeMethod(func(ctx context.Context, req filesystem.DownloadBeginReq) (any, error) {
			id, totals, err := b.BeginDownload(ctx, b.cwd, req, fileTicketTTL)
			if err != nil {
				return nil, err
			}
			key, err := b.issueTicket(scope, req.Ref, id, dataTicket{ownerCtx: scope.ctx, download: func(ctx context.Context, dst io.Writer) error {
				return b.Send(ctx, id, dst)
			}})
			return struct {
				fileTicketResult
				Roots   int   `json:"roots"`
				Entries int   `json:"entries"`
				Size    int64 `json:"size"`
			}{fileTicketResult{key, fileTicketTTL.Milliseconds()}, totals.Roots, totals.Entries, totals.Size}, err
		})(ctx, args)
	default:
		return nil, &session.MethodNotFoundError{Method: method}
	}
}

type fileTicketResult struct {
	Ticket  string `json:"ticket"`
	Expires int64  `json:"expires_in_ms"`
}

func (b *filesystemBlock) issueTicket(scope *connectionScope, ref, id string, ticket dataTicket) (string, error) {
	release := func() { b.CancelReservation(id) }
	ticket.owner, ticket.ref, ticket.ttl, ticket.cancel = scope.id, ref, fileTicketTTL, release
	key, err := scope.data.issue(ticket)
	if err != nil {
		release()
	}
	return key, err
}
