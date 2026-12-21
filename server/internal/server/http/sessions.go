package http

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/rvabraham/spot/server/internal/netapi"
	"github.com/rvabraham/spot/server/internal/script"
	"github.com/rvabraham/spot/server/internal/server"
	"github.com/rvabraham/spot/server/internal/session"
	"github.com/rvabraham/spot/server/internal/sessionapi"
	"github.com/rvabraham/spot/server/sdk/apitypes"
)

// SessionControl exposes the clean session model through the fixture control protocol.
type SessionControl struct {
	mu            sync.RWMutex
	sessions      []*session.Session
	options       []session.Option
	closed        bool
	transitioning int
	maxSessions   uint
	apiRevision   int
	creating      uint
	exitEmpty     bool
	hadSession    bool
	stop          func()
	data          dataTickets
	hosts         fixtureHosts
	remote        remoteSessions
	fixture       fixtureState
	reconnects    reconnectClients
	events        *server.EventBus
	config        configState
	registry      *Registry
	plugins       pluginRuntime
	tailscale     server.TailscaleController
	pairing       server.PairingController
}

func NewSessionControl(authorize func(*http.Request) bool, options ...session.Option) (*SessionControl, Control, error) {
	return NewSessionControlRevision(authorize, Revision, options...)
}

func NewSessionControlRevision(authorize func(*http.Request) bool, revision int, options ...session.Option) (*SessionControl, Control, error) {
	newRegistry := NewRegistry
	if revision == PreviewRevision {
		newRegistry = newPreviewRegistry
		options = append(slices.Clone(options), audioCreator(), session.WithFlavorBlockLabels())
	}
	registry, err := newRegistry()
	if err != nil {
		return nil, Control{}, err
	}
	store := &SessionControl{options: slices.Clone(options), events: server.NewEventBus(256), apiRevision: revision, registry: registry}
	store.config.path, store.config.pathErr = script.ConfigPath()
	store.fixture.started = time.Now().UTC()
	store.fixture.instance = strings.TrimPrefix(apitypes.NewSessionID().String(), "session:")
	store.fixture.host = strings.TrimPrefix(apitypes.NewSessionID().String(), "session:")
	methods := store.methods()
	store.addPlacementMethods(methods)
	store.addFixtureMethods(methods)
	store.addTailscaleMethods(methods)
	store.addPairingMethods(methods)
	methods["target.resolve"] = decodeMethod(store.resolveTargets)
	methods["target.complete"] = decodeMethod(store.completeTargets)
	methods["block.event"] = inSession(store, blockInput)
	methods["client.action"] = decodeMethod(store.clientAction(registry))
	methods["client.key"] = inSession(store, clientKey)
	methods["client.keymap"] = decodeMethod(store.keymap(registry))
	methods["client.set_script"] = decodeMethod(setClientScript)
	methods["client.undo_close"] = decodeMethod(undoClose)
	methods["server.config_reload"] = decodeMethod(store.reloadConfig)
	methods["server.stop"] = decodeMethod(store.stopServer)
	methods["server.apple.privacy_status"] = decodeMethod(applePrivacyStatus)
	methods["server.apple.grant_file_access"] = decodeMethod(appleGrantFileAccess)
	methods["client.perform"] = decodeMethod(store.performAction)
	methods["client.reply"] = decodeMethod(store.fixture.replyPerform)
	methods["data.connect"] = inSession(store, connectBlockData)
	methods["focus_history.reverse"] = decodeMethod(reverseFocus)
	methods["hosts.list"] = decodeMethod(store.hosts.list)
	methods["hosts.put"] = decodeMethod(store.putHost)
	methods["hosts.remove"] = decodeMethod(store.removeHost)
	store.addOwnershipMethods(methods)
	methods["session.attach_all"] = decodeMethod(store.attachAll)
	if revision == PreviewRevision {
		methods["server.plugin_restart"] = decodeMethod(store.restartPreviewPlugin)
	}
	methods["session.bootstrap"] = decodeMethod(store.bootstrap)
	methods["block.method"] = inSession(store, func(ctx context.Context, sess *session.Session, args struct {
		blockTarget
		Method string          `json:"method"`
		Args   json.RawMessage `json:"args"`
	}) (any, error) {
		if block, ok := sess.Block(args.BlockID); args.Method == "input" && ok && block.CreatorName() == "com.superlogical.terminal" {
			return store.terminalInput(ctx, sess, args.BlockID, args.Args)
		}
		if args.Method == "drag" || args.Method == "drop" || args.Method == "status" {
			if block, ok := sess.Block(args.BlockID); ok {
				full := block.CreatorName() + "." + args.Method
				if since := previewMethodRevisions[full]; since != 0 {
					if revision != PreviewRevision {
						return nil, &session.MethodNotFoundError{Method: args.Method}
					}
					if scope, _ := ctx.Value(connectionKey{}).(*connectionScope); scope != nil && scope.apiRevision < since {
						return nil, previewRevisionError(full, since, scope.apiRevision, revision)
					}
					if full == audioCreatorName+".status" {
						return store.audioStatus(ctx, sess, args.BlockID, args.Args)
					}
					return previewBlockCall(ctx, sess, args.BlockID, block.CreatorName(), args.Method, args.Args)
				}
			}
		}
		return callBlockMethod(ctx, sess, args.BlockID, "", args.Method, args.Args)
	})
	methods["session.describe_block"] = inSession(store, store.describeBlock)
	methods["session.help"] = inSession(store, registry.sessionHelp)
	methods["block_creator.list"] = decodeMethod(func(_ context.Context, _ struct{}) (any, error) {
		probe, err := session.New(store.options...)
		if err != nil {
			return nil, err
		}
		defer probe.Close()
		result := sessionapi.ListBlockCreators(registry.blocks, slices.Collect(probe.Creators()), registry.creatorDetails, store.fixture.host)
		store.plugins.listCreators(result["creators"])
		return result, nil
	})
	for full, creator := range registry.creators {
		name, ok := strings.CutPrefix(full, creator+".")
		if !ok {
			return nil, Control{}, fmt.Errorf("method %s does not match creator %s", full, creator)
		}
		methods[full] = inSession(store, func(ctx context.Context, sess *session.Session, input struct {
			blockTarget
			Args json.RawMessage `json:"args"`
		}) (any, error) {
			if full == previewTerminalInput {
				return store.terminalInput(ctx, sess, input.BlockID, input.Args)
			}
			if full == audioCreatorName+".status" {
				return store.audioStatus(ctx, sess, input.BlockID, input.Args)
			}
			if name == "drag" || name == "drop" {
				return previewBlockCall(ctx, sess, input.BlockID, creator, name, input.Args)
			}
			return callBlockMethod(ctx, sess, input.BlockID, creator, name, input.Args)
		})
	}
	return store, Control{Authorize: authorize, Registry: registry, APIRevision: revision, Methods: methods, connectionContext: store.connectionScope, dataHandler: &store.data}, nil
}

func (s *SessionControl) terminalInput(ctx context.Context, sess *session.Session, block apitypes.BlockID, args json.RawMessage) (any, error) {
	if s.apiRevision < previewTerminalInputSince {
		return nil, &netapi.MethodNotFoundError{Method: previewTerminalInput}
	}
	scope, _ := ctx.Value(connectionKey{}).(*connectionScope)
	if scope == nil || scope.attached[sess.ID()] == nil {
		return nil, &netapi.CodeError{Code: "conflict", Err: fmt.Errorf("stream is not attached to session %s", sess.ID())}
	}
	if scope.apiRevision < previewTerminalInputSince {
		return nil, &netapi.CodeError{Code: "revision_too_low", Err: fmt.Errorf(
			"method %q needs API revision %d, but this connection uses revision %d (the server supports 0 to %d)",
			previewTerminalInput, previewTerminalInputSince, scope.apiRevision, s.apiRevision)}
	}
	return callBlockMethod(ctx, sess, block, "com.superlogical.terminal", "input", args)
}

func callBlockMethod(ctx context.Context, sess *session.Session, id apitypes.BlockID, creator, method string, args json.RawMessage) (any, error) {
	if arg := bytes.TrimSpace(args); len(arg) > 0 && arg[0] != '{' {
		return nil, errors.New("bad_request: args must be an object")
	}
	if method == "drag" || method == "drop" {
		ctx = context.WithValue(ctx, dropTargetKey{}, dropTarget{sess, id})
	}
	return sess.CallBlockAPI(ctx, id, creator, method, args)
}

func (s *SessionControl) Close() {
	s.mu.Lock()
	s.closed = true
	all := s.sessions
	s.sessions = nil
	s.mu.Unlock()
	s.reconnects.close()
	for _, sess := range all {
		sess.Close()
	}
	s.plugins.close()
	s.data.close()
	s.config.close()
}

func (s *SessionControl) lookup(id apitypes.SessionID) (*session.Session, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	for _, sess := range s.sessions {
		if sess.ID() == id {
			return sess, nil
		}
	}
	return nil, errors.New("session_not_found")
}

type sessionSummary struct {
	ID    apitypes.SessionID `json:"session_id"`
	Label apitypes.Label     `json:"label"`
}

type sessionListResult struct {
	Sessions []sessionSummary `json:"sessions"`
}

type sessionTarget struct {
	SessionID apitypes.SessionID `json:"session_id"`
}

func (t sessionTarget) target() apitypes.SessionID { return t.SessionID }

type blockTarget struct {
	sessionTarget
	BlockID apitypes.BlockID `json:"block_id"`
}
type windowTarget struct {
	sessionTarget
	WindowID apitypes.WindowID `json:"window_id"`
}
type relativeTarget struct {
	sessionTarget
	Wrap bool `json:"wrap"`
}
type revisionResult struct {
	Revision uint64 `json:"revision"`
}

func decodeMethod[T any](f func(context.Context, T) (any, error)) Method {
	return func(ctx context.Context, data json.RawMessage) (any, error) {
		var args T
		if err := netapi.DecodeArgs(data, &args); err != nil {
			return nil, err
		}
		return f(ctx, args)
	}
}

func inSession[T interface{ target() apitypes.SessionID }](s *SessionControl, f func(context.Context, *session.Session, T) (any, error)) Method {
	return decodeMethod(func(ctx context.Context, args T) (any, error) {
		if args.target().IsZero() {
			return nil, errors.New("bad_request: session_id is required")
		}
		sess, err := s.lookup(args.target())
		if err != nil {
			return nil, err
		}
		return f(ctx, sess, args)
	})
}

func inSessionWithRemoteBlocks[T interface{ target() apitypes.SessionID }](s *SessionControl, f func(context.Context, *session.Session, T) (any, error)) Method {
	return inSession(s, func(ctx context.Context, sess *session.Session, args T) (any, error) {
		return f(sessionapi.WithRemoteBlockCreator(ctx, s.createRemoteBlock), sess, args)
	})
}

func revision[T interface{ target() apitypes.SessionID }](s *SessionControl, f func(*session.Session, T) (uint64, error)) Method {
	return inSession(s, func(_ context.Context, sess *session.Session, args T) (any, error) {
		rev, err := f(sess, args)
		return revisionResult{rev}, err
	})
}

func relative(s *SessionControl, f func(*session.Session, bool) (bool, uint64)) Method {
	return revision(s, func(sess *session.Session, args relativeTarget) (uint64, error) {
		_, rev := f(sess, args.Wrap)
		return rev, nil
	})
}

type createSessionArgs struct {
	Label   apitypes.Label          `json:"label"`
	Initial []sessionapi.WindowSpec `json:"initial_windows"`
}

func (s *SessionControl) SetMaxSessions(limit uint) {
	s.mu.Lock()
	s.maxSessions = limit
	s.mu.Unlock()
}

func (s *SessionControl) create(ctx context.Context, args createSessionArgs) (any, error) {
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return nil, errors.New("session control closed")
	}
	if s.maxSessions > 0 && uint(len(s.sessions))+s.creating >= s.maxSessions {
		s.mu.Unlock()
		return nil, fmt.Errorf("%w: the server already has its maximum of %d sessions", session.ErrLimitReached, s.maxSessions)
	}
	s.transitioning++
	s.creating++
	s.mu.Unlock()
	defer func() {
		s.mu.Lock()
		s.creating--
		s.transitioning--
		s.maybeExitEmptyLocked()
		s.mu.Unlock()
	}()

	options := append(slices.Clone(s.options), session.WithSessionLabel(args.Label))
	sess, err := session.New(options...)
	if err != nil {
		return nil, err
	}
	result := struct {
		sessionTarget
		Initial []newWindowResult `json:"initial_windows,omitempty"`
	}{sessionTarget: sessionTarget{sess.ID()}}
	ctx = sessionapi.WithRemoteBlockCreator(ctx, s.createRemoteBlock)
	for _, spec := range args.Initial {
		window, err := sessionapi.NewWindow(ctx, sess, spec)
		if err != nil {
			sess.Close()
			return nil, err
		}
		result.Initial = append(result.Initial, window)
	}
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		sess.Close()
		return nil, errors.New("session control closed")
	}
	s.sessions = append(s.sessions, sess)
	s.hadSession = true
	_, _ = s.events.Publish("session_created", map[string]any{"session": sessionSummary{sess.ID(), sess.Label()}})
	sess.EventListenerFunc(func(event apitypes.SessionEventPayload) { s.publishSessionEvent(sess.ID(), event) })
	s.mu.Unlock()
	return result, nil
}

func (s *SessionControl) list(_ context.Context, _ struct{}) (any, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	result := sessionListResult{Sessions: make([]sessionSummary, 0, len(s.sessions))}
	for _, sess := range s.sessions {
		result.Sessions = append(result.Sessions, sessionSummary{sess.ID(), sess.Label()})
	}
	return result, nil
}

type destroySessionArgs struct {
	sessionTarget
	closeUndoOptions
}

func (s *SessionControl) destroy(ctx context.Context, args destroySessionArgs) (any, error) {
	if args.SessionID.IsZero() {
		return nil, errors.New("bad_request: session_id is required")
	}
	s.mu.Lock()
	for i, sess := range s.sessions {
		if sess.ID() == args.SessionID {
			s.sessions = slices.Delete(s.sessions, i, i+1)
			s.transitioning++
			s.mu.Unlock()
			defer s.endSessionTransition()
			if ttl := args.duration(); ttl > 0 && !sess.FocusedPlace().WindowID.IsZero() {
				if scope := closeUndoOwner(ctx, sess, args.Undoable); scope != nil {
					s.holdSession(scope, sess, i, ttl)
					return struct{}{}, nil
				}
			}
			sess.Close()
			s.fixture.removeSession(args.SessionID)
			_, _ = s.events.Publish("session_destroyed", sessionTarget{args.SessionID})
			return struct{}{}, nil
		}
	}
	s.mu.Unlock()
	if s.apiRevision == PreviewRevision {
		return nil, previewError("session_not_found", "session %s not found", args.SessionID)
	}
	return nil, errors.New("session_not_found")
}

func (s *SessionControl) endSessionTransition() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.transitioning--
	s.maybeExitEmptyLocked()
}

func (s *SessionControl) methods() map[string]Method {
	return map[string]Method{
		"session.attach": inSession(s, attachSession),
		"session.detach": decodeMethod(detachSession),
		"session.zoom_block": inSession(s, func(_ context.Context, sess *session.Session, args struct {
			blockTarget
			Window apitypes.WindowID `json:"window_id"`
			Zoom   *bool             `json:"zoom"`
		}) (any, error) {
			id, zoomed, rev, err := sessionapi.ZoomBlock(sess, args.BlockID, args.Window, args.Zoom)
			return struct {
				revisionResult
				Block  apitypes.BlockID `json:"block_id"`
				Zoomed bool             `json:"zoomed"`
			}{revisionResult{rev}, id, zoomed}, err
		}),
		"session.create":  decodeMethod(s.create),
		"session.list":    decodeMethod(s.list),
		"session.destroy": decodeMethod(s.destroy),
		"session.move":    decodeMethod(s.move),
		"session.view": inSession(s, func(_ context.Context, sess *session.Session, _ sessionTarget) (any, error) {
			return sessionapi.View(sess.Record(), s.blockPresentation()...), nil
		}),
		"session.list_blocks": inSession(s, func(_ context.Context, sess *session.Session, _ sessionTarget) (any, error) {
			return struct {
				Blocks []blockView `json:"blocks"`
			}{sessionapi.ListBlocks(sess.Record(), s.blockPresentation()...)}, nil
		}),
		"session.set_label": revision(s, func(sess *session.Session, args struct {
			sessionTarget
			Label apitypes.Label `json:"label"`
		}) (uint64, error) {
			return sessionapi.SetLabel(sess, args.Label)
		}),
		"session.set_block_label": revision(s, func(sess *session.Session, args struct {
			blockTarget
			Label apitypes.Label `json:"label"`
		}) (uint64, error) {
			return sessionapi.SetBlockLabel(sess, args.BlockID, args.Label)
		}),
		"session.set_window_label": revision(s, func(sess *session.Session, args struct {
			windowTarget
			Label apitypes.Label `json:"label"`
		}) (uint64, error) {
			return sessionapi.SetWindowLabel(sess, args.WindowID, args.Label)
		}),
		"session.focus_block": revision(s, func(sess *session.Session, args blockTarget) (uint64, error) {
			return sessionapi.FocusBlock(sess, args.BlockID)
		}),
		"session.focus_window": revision(s, func(sess *session.Session, args windowTarget) (uint64, error) {
			return sessionapi.FocusWindow(sess, args.WindowID)
		}),
		"session.focus_next_window":     relative(s, sessionapi.FocusNextWindow),
		"session.focus_previous_window": relative(s, sessionapi.FocusPreviousWindow),
		"session.focus_next_pane":       relative(s, sessionapi.FocusNextPane),
		"session.focus_previous_pane":   relative(s, sessionapi.FocusPreviousPane),
		"session.move_window": revision(s, func(sess *session.Session, args struct {
			windowTarget
			Before apitypes.WindowID `json:"before_window_id"`
		}) (uint64, error) {
			return sessionapi.MoveWindow(sess, args.WindowID, args.Before)
		}),
		"session.merge_window": revision(s, func(sess *session.Session, args struct {
			windowTarget
			Into apitypes.WindowID `json:"into_window_id"`
		}) (uint64, error) {
			return sess.MergeWindow(args.WindowID, args.Into)
		}),
		"session.transfer_window": decodeMethod(func(ctx context.Context, args server.TransferWindowInput) (any, error) {
			if s.apiRevision == PreviewRevision && !args.SessionID.IsZero() && !args.WindowID.IsZero() && args.SessionID == args.ToSessionID {
				return nil, previewError("bad_request", "to_session_id must identify a different session; use session.move_window to reorder windows within a session")
			}
			return server.TransferWindow(ctx, args, func(id apitypes.SessionID) (*session.Session, bool) {
				sess, err := s.lookup(id)
				return sess, err == nil
			})
		}),
		"session.detach_block": revision(s, func(sess *session.Session, args blockTarget) (uint64, error) {
			return sessionapi.DetachBlock(sess, args.BlockID)
		}),
		"session.close_window": inSession(s, func(ctx context.Context, sess *session.Session, args struct {
			sessionTarget
			sessionapi.CloseWindowInput
			UndoHoldSeconds *int `json:"undo_hold_seconds"`
		}) (any, error) {
			var hold func(apitypes.WindowID) (uint64, error)
			ttl := (closeUndoOptions{UndoHoldSeconds: args.UndoHoldSeconds}).duration()
			if scope := closeUndoOwner(ctx, sess, args.Undoable && ttl > 0); scope != nil {
				hold = func(window apitypes.WindowID) (uint64, error) {
					_, rev, err := holdClose(scope, sess, apitypes.BlockID{}, window, false, true, ttl)
					return rev, err
				}
			}
			rev, err := sessionapi.CloseWindow(sess, args.CloseWindowInput, hold)
			return revisionResult{rev}, err
		}),
		"session.swap_blocks": revision(s, func(sess *session.Session, args struct {
			blockTarget
			Other apitypes.BlockID `json:"other_block_id"`
		}) (uint64, error) {
			return sessionapi.SwapBlocks(sess, args.BlockID, args.Other)
		}),
		"session.new_block":  inSessionWithRemoteBlocks(s, newDetachedBlock),
		"session.new_window": inSessionWithRemoteBlocks(s, newWindow),
		"session.new_split":  inSessionWithRemoteBlocks(s, newSplit),
	}
}

func (s *SessionControl) move(_ context.Context, args struct {
	sessionTarget
	Before apitypes.SessionID `json:"before_session_id"`
}) (any, error) {
	if args.SessionID.IsZero() {
		return nil, errors.New("bad_request: session_id is required")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	index := func(id apitypes.SessionID) int {
		return slices.IndexFunc(s.sessions, func(sess *session.Session) bool { return sess.ID() == id })
	}
	from := index(args.SessionID)
	if from < 0 {
		return nil, errors.New("session_not_found")
	}
	to := len(s.sessions)
	if !args.Before.IsZero() {
		to = index(args.Before)
		if to < 0 {
			return nil, errors.New("before session not found")
		}
	}
	item := s.sessions[from]
	if from < to {
		copy(s.sessions[from:to-1], s.sessions[from+1:to])
		s.sessions[to-1] = item
	} else if from > to {
		copy(s.sessions[to+1:from+1], s.sessions[to:from])
		s.sessions[to] = item
	}
	if from > to || from < to-1 {
		_, _ = s.events.Publish("session_moved", args)
	}
	return struct{}{}, nil
}

type newSplitArgs struct {
	sessionTarget
	sessionapi.NewSplitInput
}

func newSplit(ctx context.Context, sess *session.Session, args newSplitArgs) (any, error) {
	return sessionapi.NewSplit(ctx, sess, args.NewSplitInput, previewAttachedClient(ctx, sess))
}

func previewAttachedClient(ctx context.Context, sess *session.Session) string {
	scope, _ := ctx.Value(connectionKey{}).(*connectionScope)
	if scope != nil && scope.apiRevision >= PreviewRevision && scope.attached[sess.ID()] == sess {
		return scope.id
	}
	return ""
}

type newBlockArgs struct {
	sessionTarget
	sessionapi.BlockSpec
}

func newDetachedBlock(ctx context.Context, sess *session.Session, args newBlockArgs) (any, error) {
	tunnel := strings.HasPrefix(args.Flavor, tunnelCreator+".")
	scope, _ := ctx.Value(connectionKey{}).(*connectionScope)
	if tunnel && (scope == nil || scope.attached[sess.ID()] != sess) {
		return nil, errors.New("conflict: tunnel creation requires an attached client")
	}
	b, err := args.BlockSpec.Create(ctx, sess)
	if err != nil {
		return nil, err
	}
	if owner := previewAttachedClient(ctx, sess); owner != "" && !tunnel {
		if _, err := sess.OwnBlocks(owner, []apitypes.BlockID{b.ID()}, "take"); err != nil {
			return nil, errors.Join(err, sess.DiscardBlock(b.ID()))
		}
	}
	if tunnel {
		if _, err := sess.OwnBlocks(scope.id, []apitypes.BlockID{b.ID()}, "take"); err != nil {
			return nil, errors.Join(err, sess.DiscardBlock(b.ID()))
		}
	}
	return struct {
		revisionResult
		BlockID apitypes.BlockID `json:"block_id"`
	}{revisionResult{sess.Record().ViewRevision}, b.ID()}, nil
}

type newWindowArgs struct {
	sessionTarget
	sessionapi.WindowSpec
}

type newWindowResult = sessionapi.NewWindowResult

func newWindow(ctx context.Context, sess *session.Session, args newWindowArgs) (any, error) {
	return sessionapi.NewWindow(ctx, sess, args.WindowSpec)
}
