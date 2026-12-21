package http

import (
	"context"
	"errors"
	"fmt"
	"slices"

	"github.com/rvabraham/spot/server/internal/session"
	"github.com/rvabraham/spot/server/sdk/apitypes"
)

// Records snapshots all sessions after the foreground server drains requests.
func (s *SessionControl) Records(ctx context.Context) ([]session.Record, error) {
	s.mu.RLock()
	all := slices.Clone(s.sessions)
	s.mu.RUnlock()
	out := make([]session.Record, 0, len(all))
	for _, sess := range all {
		record, err := sess.RecordWithSnapshots(ctx)
		if err != nil {
			return nil, fmt.Errorf("snapshot session %s: %w", sess.ID(), err)
		}
		out = append(out, record)
	}
	return out, ctx.Err()
}

func (s *SessionControl) TerminalStateRecords(clean bool) []session.Record {
	s.mu.RLock()
	all := slices.Clone(s.sessions)
	s.mu.RUnlock()
	out := make([]session.Record, 0, len(all))
	for _, sess := range all {
		out = append(out, sess.RecordWithTerminalState(clean))
	}
	return out
}

// RestoreRecords restores fixture state before the server begins accepting requests.
func (s *SessionControl) RestoreRecords(ctx context.Context, records []*session.Record) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed || len(s.sessions) != 0 {
		return errors.New("restore requires an empty session control")
	}
	if s.maxSessions > 0 && uint(len(records)) > s.maxSessions {
		return fmt.Errorf("%w: saved state exceeds the maximum of %d sessions", session.ErrLimitReached, s.maxSessions)
	}
	seen := make(map[apitypes.SessionID]bool, len(records))
	var restored []*session.Session
	defer func() {
		for _, sess := range restored {
			sess.Close()
		}
	}()
	for _, record := range records {
		if record == nil || record.SessionID.IsZero() || seen[record.SessionID] {
			return errors.New("invalid or duplicate saved session ID")
		}
		sess, report, err := session.Restore(ctx, record, s.options...)
		if err != nil {
			return fmt.Errorf("restore session %s: %w", record.SessionID, err)
		}
		restored = append(restored, sess)
		if len(report.SkippedBlocks) != 0 {
			return fmt.Errorf("restore block %s: %w", report.SkippedBlocks[0].BlockID, report.SkippedBlocks[0].Err)
		}
		if len(report.SkippedWindows) != 0 {
			return fmt.Errorf("restore window %s: %w", report.SkippedWindows[0].WindowID, report.SkippedWindows[0].Err)
		}
		seen[record.SessionID] = true
		sess.EventListenerFunc(func(event apitypes.SessionEventPayload) { s.publishSessionEvent(sess.ID(), event) })
	}
	s.sessions = restored
	s.hadSession = len(restored) != 0
	restored = nil
	return nil
}
