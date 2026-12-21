package http

import (
	"context"
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/rvabraham/spot/server/internal/session"
	"github.com/rvabraham/spot/server/internal/sessionapi"
	"github.com/rvabraham/spot/server/sdk/apitypes"
)

type closePlace = sessionapi.ClosePlace

func undoClose(ctx context.Context, _ struct{}) (any, error) {
	scope, _ := ctx.Value(connectionKey{}).(*connectionScope)
	if scope == nil {
		return nil, errors.New("not_found: nothing to undo")
	}
	result, err := scope.undo.Undo()
	if scope.apiRevision >= PreviewRevision && err != nil && strings.HasPrefix(err.Error(), "not_found: ") {
		return nil, previewError("not_found", "%s", strings.TrimPrefix(err.Error(), "not_found: "))
	}
	return result, err
}

func closeUndoOwner(ctx context.Context, sess *session.Session, undoable bool) *connectionScope {
	scope, _ := ctx.Value(connectionKey{}).(*connectionScope)
	if !undoable || scope == nil || scope.attached[sess.ID()] != sess || !sess.HasClient(scope.id) {
		return nil
	}
	return scope
}

type closeUndoOptions struct {
	Undoable        bool `json:"undoable"`
	UndoHoldSeconds *int `json:"undo_hold_seconds"`
}

func (opts closeUndoOptions) duration() time.Duration {
	if opts.UndoHoldSeconds == nil {
		return time.Minute
	}
	return time.Duration(min(3600, max(0, *opts.UndoHoldSeconds))) * time.Second
}

func holdClose(scope *connectionScope, sess *session.Session, block apitypes.BlockID, window apitypes.WindowID, keepLast, wholeWindow bool, ttl time.Duration) (apitypes.BlockID, uint64, error) {
	id, rev, held, err := sess.HoldClose(block, window, keepLast, wholeWindow)
	if err != nil || held == nil {
		return id, rev, err
	}
	for _, id := range held.IDs() {
		cancelHeldTerminalStreams(sess, id)
	}
	scope.undo.Add(sess.ID(), ttl, held.Release, func() (closePlace, error) {
		place, err := held.Restore()
		if err != nil {
			return closePlace{}, err
		}
		if sess.HasClient(scope.id) {
			_, _ = sess.OwnBlocks(scope.id, held.IDs(), "take")
		}
		return closePlace{Session: sess.ID(), Window: place.WindowID, Block: place.BlockID}, nil
	})
	return id, rev, nil
}

func cancelHeldTerminalStreams(sess *session.Session, id apitypes.BlockID) {
	_ = sess.WithBlockImplementation(id, func(impl session.BlockImplementation) error {
		if term, ok := impl.(*terminalBlock); ok {
			term.mu.Lock()
			term.outputMux().CancelLeases()
			term.mu.Unlock()
		}
		return nil
	})
}

func (s *SessionControl) holdSession(scope *connectionScope, sess *session.Session, index int, ttl time.Duration) {
	id := sess.ID()
	for block := range sess.Blocks() {
		cancelHeldTerminalStreams(sess, block.ID())
	}
	for client := range sess.Clients() {
		sess.DisconnectClient(client.ID, false)
	}
	s.fixture.removeSession(id)
	delete(scope.attached, id)
	_, _ = s.events.Publish("session_destroyed", sessionTarget{id})
	scope.undo.Add(id, ttl, sess.Close, func() (closePlace, error) {
		s.mu.Lock()
		defer s.mu.Unlock()
		if s.closed {
			return closePlace{}, errors.New("session control closed")
		}
		if s.maxSessions > 0 && uint(len(s.sessions))+s.creating >= s.maxSessions {
			return closePlace{}, session.ErrLimitReached
		}
		index = min(index, len(s.sessions))
		s.sessions = slices.Insert(s.sessions, index, sess)
		_, _ = s.events.Publish("session_created", map[string]any{"session": sessionSummary{id, sess.Label()}})
		if index+1 < len(s.sessions) {
			_, _ = s.events.Publish("session_moved", map[string]any{"session_id": id, "before_session_id": s.sessions[index+1].ID()})
		}
		place := sess.FocusedPlace()
		return closePlace{Session: id, Window: place.WindowID, Block: place.BlockID}, nil
	})
}
