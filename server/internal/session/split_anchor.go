package session

import (
	"encoding/json"
	"strings"

	"github.com/rvabraham/spot/server/internal/layout"
	"github.com/rvabraham/spot/server/sdk/apitypes"
)

type blockAnchor struct{ apitypes.BlockID }
type splitAnchor struct{ apitypes.SplitID }

func BlockAnchor(id apitypes.BlockID) Anchor { return blockAnchor{id} }
func SplitAnchor(id apitypes.SplitID) Anchor { return splitAnchor{id} }

func (a blockAnchor) IsZero() bool                     { return a.BlockID.IsZero() }
func (a splitAnchor) IsZero() bool                     { return a.SplitID.IsZero() }
func (a blockAnchor) String() string                   { return a.BlockID.String() }
func (a splitAnchor) String() string                   { return a.SplitID.String() }
func (a blockAnchor) MarshalJSON() ([]byte, error)     { return a.BlockID.MarshalJSON() }
func (a splitAnchor) MarshalJSON() ([]byte, error)     { return a.SplitID.MarshalJSON() }
func (a *blockAnchor) UnmarshalJSON(data []byte) error { return a.BlockID.UnmarshalJSON(data) }
func (a *splitAnchor) UnmarshalJSON(data []byte) error { return a.SplitID.UnmarshalJSON(data) }

// ? Streaming encoding uses the fixture's standard JSON encoder rather than jsontext.
func (a blockAnchor) MarshalJSONTo(enc *json.Encoder) error { return enc.Encode(a.BlockID) }
func (a splitAnchor) MarshalJSONTo(enc *json.Encoder) error { return enc.Encode(a.SplitID) }

func (a blockAnchor) Short() string { return anchorShort(a.String(), a.IsZero()) }
func (a splitAnchor) Short() string { return anchorShort(a.String(), a.IsZero()) }

func anchorShort(value string, zero bool) string {
	if zero {
		return ""
	}
	return value[len(value)-6:]
}

func (a blockAnchor) HasSuffix(suffix string) bool {
	return !a.IsZero() && strings.HasSuffix(a.String(), suffix)
}

func (a splitAnchor) HasSuffix(suffix string) bool {
	return !a.IsZero() && strings.HasSuffix(a.String(), suffix)
}

func (a blockAnchor) MaxJSONEncodedLen() int { return len("block:") + 36 + 2 }
func (a splitAnchor) MaxJSONEncodedLen() int { return len("split:") + 36 + 2 }

func (a blockAnchor) window(s *Session) (*Window, error) {
	w, _, ok := s.blockPlacement(a.BlockID)
	if !ok {
		return nil, &BlockPlacementError{BlockID: a.BlockID}
	}
	return w, nil
}

func (a blockAnchor) resolveLocked(s *Session, w *Window) (layout.PaneRef, error) {
	block := s.blocks[a.BlockID]
	if block == nil || block.state != 0 {
		return layout.PaneRef{}, ErrBlockNotFound
	}
	ref, ok := w.blockRefLocked(a.BlockID)
	if !ok {
		return layout.PaneRef{}, &BlockPlacementError{BlockID: a.BlockID}
	}
	return ref, nil
}

func (a blockAnchor) matchesLocked(_ *Window, node layout.Node[apitypes.BlockID]) bool {
	leaf, ok := node.(layout.Leaf[apitypes.BlockID])
	return ok && leaf.Value == a.BlockID
}

func (a splitAnchor) window(s *Session) (*Window, error) {
	w := s.windowWithSplit(a.SplitID)
	if w == nil {
		return nil, &SplitNotFoundError{SplitID: a.SplitID}
	}
	return w, nil
}

func (a splitAnchor) resolveLocked(_ *Session, w *Window) (layout.PaneRef, error) {
	if ref, ok := w.splitRefLocked(a.SplitID); ok {
		return ref, nil
	}
	return layout.PaneRef{}, &SplitNotFoundError{SplitID: a.SplitID}
}

func (a splitAnchor) matchesLocked(w *Window, node layout.Node[apitypes.BlockID]) bool {
	split, ok := node.(layout.Split)
	return ok && w.splitIDs[split.ID] == a.SplitID
}

func (s *Session) AnchorWindow(anchor Anchor) (*Window, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if anchor == nil {
		return nil, validationErrorf("anchor is required")
	}
	return anchor.window(s)
}

func (s *Session) windowWithSplit(id apitypes.SplitID) *Window {
	for _, w := range s.windows {
		if _, ok := w.splitRefLocked(id); ok {
			return w
		}
	}
	return nil
}
