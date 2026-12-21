package sessionapi

import (
	"sort"

	"github.com/rvabraham/spot/server/internal/session"
	"github.com/rvabraham/spot/server/sdk/apitypes"
)

type FocusFilter struct {
	SessionID    apitypes.SessionID `json:"session_id"`
	NotSessionID apitypes.SessionID `json:"not_session_id"`
	WindowID     apitypes.WindowID  `json:"window_id"`
	NotWindowID  apitypes.WindowID  `json:"not_window_id"`
	Cursor       *uint64            `json:"cursor"`
}

type focusEntry struct {
	id uint64
	session.FocusPlace
	sessionID apitypes.SessionID
}

func (f FocusFilter) matches(e focusEntry) bool {
	return (f.SessionID.IsZero() || f.SessionID == e.sessionID) &&
		(f.NotSessionID.IsZero() || f.NotSessionID != e.sessionID) &&
		(f.WindowID.IsZero() || f.WindowID == e.WindowID) &&
		(f.NotWindowID.IsZero() || f.NotWindowID != e.WindowID)
}

type FocusHistory struct {
	last    map[apitypes.SessionID]session.FocusPlace
	entries []focusEntry
	next    uint64
	current focusEntry
}

// ? Fixture history samples attached sessions at control request boundaries.
func (history *FocusHistory) Record(attached map[apitypes.SessionID]*session.Session, appendHistory bool) {
	if len(attached) == 0 && len(history.last) == 0 {
		return
	}
	places := make(map[apitypes.SessionID]session.FocusPlace, len(attached))
	var changed []apitypes.SessionID
	for id, sess := range attached {
		place := sess.FocusedPlace()
		places[id] = place
		if appendHistory && !place.BlockID.IsZero() && history.last[id] != place {
			changed = append(changed, id)
		}
	}
	history.last = places
	sort.Slice(changed, func(i, j int) bool { return changed[i].String() < changed[j].String() })
	for _, id := range changed {
		history.next++
		history.current = focusEntry{history.next, places[id], id}
		history.entries = append(history.entries, history.current)
	}
	if n := len(history.entries) - 256; n > 0 {
		copy(history.entries, history.entries[n:])
		history.entries = history.entries[:256]
	}
}

func (history *FocusHistory) Reverse(attached map[apitypes.SessionID]*session.Session, filter FocusFilter) any {
	history.Record(attached, true)
	for i := len(history.entries) - 1; i >= 0; i-- {
		entry := history.entries[i]
		if filter.Cursor != nil && entry.id >= *filter.Cursor || !filter.matches(entry) ||
			entry.sessionID == history.current.sessionID && entry.FocusPlace == history.current.FocusPlace {
			continue
		}
		sess := attached[entry.sessionID]
		if sess == nil {
			continue
		}
		if _, err := sess.FocusBlock(entry.BlockID); err != nil {
			continue
		}
		place := sess.FocusedPlace()
		history.current = focusEntry{entry.id, place, entry.sessionID}
		return struct {
			Reversed  bool               `json:"reversed"`
			Cursor    uint64             `json:"cursor"`
			SessionID apitypes.SessionID `json:"session_id"`
			WindowID  apitypes.WindowID  `json:"window_id"`
			BlockID   apitypes.BlockID   `json:"block_id"`
		}{true, entry.id, entry.sessionID, place.WindowID, place.BlockID}
	}
	return struct {
		Reversed bool `json:"reversed"`
	}{}
}
