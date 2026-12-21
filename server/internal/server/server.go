package server

import (
	"context"
	"encoding/json"
	"log"
	"maps"
	"slices"
	"sync"
	"time"

	"github.com/google/jsonschema-go/jsonschema"

	"github.com/rvabraham/spot/server/internal/netapi"
	"github.com/rvabraham/spot/server/internal/session"
	"github.com/rvabraham/spot/server/sdk/apitypes"
)

// ? The fixture does not restrict events to SDK event types.
type event any

type Server struct {
	router          *Router
	blocks          *Blocks
	creators        map[string]*session.Creator
	creatorCache    map[string]*cachedCreator
	config          *ConfigLoader
	loadMu          sync.Mutex
	configClosed    bool
	listeners       listenerSet
	statusMu        sync.RWMutex
	controllerMu    sync.RWMutex
	pairing         PairingController
	tailscale       TailscaleController
	fileAccess      fileAccessBackend
	privacy         privacyBackend
	runtime         RuntimeInfo
	stop            StopController
	persister       Persister
	persisterClosed bool
	sessions        *Sessions
	streams         streamRegistry
	closeUndo       undoCloseStacks
	data            dataAuthorizer
	hostsPath       string
	hostsWriteMu    sync.Mutex
	hostsHash       string
	hostsNotifier   *hostsNotifier
	log             *log.Logger
	revision        uint32
	minRevision     uint32
	history         *ControlHistory
	reconnectGrace  time.Duration
	readyMu         sync.Mutex
	ready           chan struct{}
	readyOnce       sync.Once
}

type Config struct {
	Logger         *log.Logger
	Runtime        RuntimeInfo
	Limits         Limits
	Revision       uint32
	MinRevision    uint32
	ReconnectGrace time.Duration
	Creators       []*session.Creator
	ConfigLoader   *ConfigLoader
	EventChanges   []EventChange
	HostsPath      string
}

func (c Config) logger() *log.Logger {
	if c.Logger == nil {
		return log.Default()
	}
	return c.Logger
}

// ? Construct the fixture's router and sessions without native transport wiring.
func NewConfig(c Config) *Server {
	s := &Server{
		log: c.logger(), router: &Router{methods: make(map[string]apiMethod)},
		revision: c.Revision, minRevision: c.MinRevision,
		reconnectGrace: c.ReconnectGrace, ready: make(chan struct{}),
		creators:  c.creators(),
		config:    c.ConfigLoader,
		history:   newControlHistory(c.Revision, c.EventChanges),
		hostsPath: c.HostsPath,
	}
	s.SetRuntimeInfo(c.Runtime)
	s.creatorCache = make(map[string]*cachedCreator, len(s.creators))
	for name, creator := range s.creators {
		s.creatorCache[name] = &cachedCreator{creator: creator}
	}
	s.sessions = NewSessions(s.emitEvent, WithLimits(c.Limits))
	if len(s.creators) != 0 {
		creators := slices.Collect(maps.Values(cloneCreators(s.creators)))
		s.sessions.setup = func(opts []session.Option) []session.Option {
			return append(opts, session.WithCreators(creators...))
		}
	}
	s.blocks = NewBlocks(s.sessions, s.log)
	s.blocks.Register(s.router)
	s.sessions.Register(s.router)
	s.registerBlockCreators()
	s.registerConfigReload()
	s.registerClientDirectory()
	s.registerClientPerform()
	s.registerStatus()
	s.registerStop()
	s.registerVersion()
	s.registerWhoami()
	s.registerPairing()
	s.registerTailscale()
	s.registerFileAccess()
	s.registerPrivacyStatus()
	s.registerHosts()
	s.hostsNotifier = s.startHostsNotifier()
	help := &helpAllHandler{server: s}
	s.router.methods["help.all"] = apiMethod{handler: help.ServeAPI}
	NewTargets(func() []session.Record {
		sessions := s.sessions.All()
		records := make([]session.Record, 0, len(sessions))
		for _, sess := range sessions {
			records = append(records, sess.Record())
		}
		return records
	}, func(id apitypes.SessionID) []ClientView {
		clients := []ClientView{}
		for _, stream := range s.clientStreams() {
			if id.IsZero() || stream.isAttached(id) {
				clients = append(clients, stream.clientView())
			}
		}
		return clients
	}).Register(s.router)
	s.router.bind()
	return s
}

type Request struct {
	Method  string
	Payload json.RawMessage
	Local   bool
}

type apiHandler func(context.Context, json.RawMessage) (any, error)

type apiMethod struct {
	handler  apiHandler
	local    bool
	ordered  bool
	describe func() HelpMethod
}

type Router struct {
	methods  map[string]apiMethod
	dispatch netapi.Router
}

func (r *Router) bind() {
	for name, method := range r.methods {
		invoke := netapi.HandlerFunc(func(ctx context.Context, req *netapi.Request) (any, error) {
			return method.handler(ctx, req.Args)
		})
		var handler netapi.HandlerDesc = netapi.DescribeHandler(invoke, netapi.MethodDesc{Method: name})
		if method.local {
			handler = netapi.LocalHandler(handler)
		}
		if method.ordered {
			handler = netapi.OrderedHandler(handler)
		}
		r.dispatch.Handle(name, handler)
	}
}

func (s *Server) Router() *Router { return s.router }

func (s *Server) Blocks() *Blocks { return s.blocks }

func (s *Server) OrderedMethod(method string) bool {
	return s.router != nil && s.router.methods[method].ordered
}

func (s *Server) localMethod(method string) bool {
	return s.router != nil && s.router.methods[method].local
}

// ? Locality is provided by the fixture caller rather than inferred from a native principal.
func (s *Server) ServeAPI(ctx context.Context, request Request) (any, error) {
	if s.localMethod(request.Method) && !isLocalCaller(ctx, request.Local) {
		return nil, &netapi.LocalMethodError{Method: request.Method}
	}
	if s.router != nil {
		if _, ok := s.router.dispatch.Lookup(request.Method); ok {
			return s.router.dispatch.ServeAPI(ctx, &netapi.Request{Method: request.Method, Args: request.Payload})
		}
	}
	if creator, short, ok := s.blockMethodAlias(request.Method); ok {
		payload, err := injectBlockMethod(request.Payload, short)
		if err != nil {
			return nil, err
		}
		return s.blocks.serveMethod(ctx, payload, creator)
	}
	return nil, &netapi.MethodNotFoundError{Method: request.Method}
}

func isLocalCaller(ctx context.Context, fallback bool) bool {
	if principal, ok := ctx.Value(streamPrincipalKey{}).(StreamPrincipal); ok {
		return principal.Local
	}
	return fallback
}

func typedHandler[In, Out any](fn func(context.Context, In) (Out, error)) apiHandler {
	return netapi.TypedHandler("", "", fn, netapi.SchemaFor[session.LayoutReq](&jsonschema.Schema{Type: "object"})).ServeArgs
}

func decodeAPIObject(raw json.RawMessage, out any) error {
	return netapi.DecodeArgs(raw, out)
}

func (s *Server) EventListener(events chan<- event) func() {
	return s.listeners.add(events)
}

func (s *Server) emitEvent(ev event) {
	encoded := s.encodeEvent(ev)
	s.listeners.emit(ev, encoded)
}

func (s *Server) Logger() *log.Logger { return s.log }

func (s *Server) Sessions() *Sessions { return s.sessions }

func (s *Server) ReconnectGrace() time.Duration { return s.reconnectGrace }

func (s *Server) Close() error {
	if s.hostsNotifier != nil {
		s.hostsNotifier.stop()
	}
	s.streams.close()
	s.data.close()
	err := s.closePersister()
	if s.sessions != nil {
		s.sessions.Close()
	}
	s.listeners.close()
	s.loadMu.Lock()
	s.configClosed = true
	if s.config != nil {
		s.config.runtime.Close()
	}
	s.loadMu.Unlock()
	return err
}

func (s *Server) encodeEvent(ev event) *wireEvent {
	data, err := json.Marshal(ev)
	if err == nil && len(data) > maxControlEventSize {
		data, err = s.replaceOversizedEvent(data)
	}
	return &wireEvent{encoded: data, err: err}
}

const maxControlEventSize = 0xfffca

type droppedEvent struct {
	EventType      string             `json:"event_type"`
	SessionID      apitypes.SessionID `json:"session_id,omitzero"`
	BlockID        apitypes.BlockID   `json:"block_id,omitzero"`
	CreatorName    string             `json:"creator_name,omitempty"`
	BlockEventName string             `json:"block_event_name,omitempty"`
	Size           int                `json:"size"`
}

func (s *Server) replaceOversizedEvent(raw json.RawMessage) (json.RawMessage, error) {
	dropped := describeDroppedEvent(raw)
	if logger := s.Logger(); logger != nil {
		logger.Printf("oversized control event dropped: type=%s size=%d", dropped.EventType, dropped.Size)
	}
	return json.Marshal(struct {
		Type    string       `json:"type"`
		Payload droppedEvent `json:"payload"`
	}{"event_dropped", dropped})
}

func describeDroppedEvent(raw json.RawMessage) droppedEvent {
	fields, kind, _ := envelopeFields(raw)
	out := droppedEvent{EventType: kind, Size: len(raw)}
	if kind != "session_event" {
		return out
	}
	var sessionEvent struct {
		SessionID apitypes.SessionID `json:"session_id"`
		Event     json.RawMessage    `json:"event"`
	}
	if json.Unmarshal(fields["payload"], &sessionEvent) != nil {
		return out
	}
	out.SessionID = sessionEvent.SessionID
	nested, kind, ok := envelopeFields(sessionEvent.Event)
	if !ok || kind != "block_event" {
		return out
	}
	var blockEvent struct {
		BlockID     apitypes.BlockID `json:"block_id"`
		CreatorName string           `json:"creator_name"`
		Name        string           `json:"name"`
	}
	if json.Unmarshal(nested["payload"], &blockEvent) != nil {
		return out
	}
	out.EventType = kind
	out.BlockID = blockEvent.BlockID
	out.CreatorName = blockEvent.CreatorName
	out.BlockEventName = blockEvent.Name
	return out
}
