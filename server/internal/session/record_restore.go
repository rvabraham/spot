package session

import (
	"context"
	"fmt"
	"runtime/debug"
	"slices"

	"github.com/rvabraham/spot/server/internal/layout"
	"github.com/rvabraham/spot/server/sdk/apitypes"
)

type PanicError struct {
	Value any
	Stack []byte
}

func (e *PanicError) Error() string {
	return fmt.Sprintf("panic: %v", e.Value)
}

func (n *NodeRecord) walk(visit func(apitypes.BlockID) bool) bool {
	if n == nil {
		return true
	}
	if n.Split == nil {
		return visit(n.BlockID)
	}
	return n.Split.Before.walk(visit) && n.Split.After.walk(visit)
}

func (n *NodeRecord) count() int {
	count := 0
	n.walk(func(apitypes.BlockID) bool {
		count++
		return true
	})
	return count
}

func (n *NodeRecord) prune(keep func(apitypes.BlockID) bool) *NodeRecord {
	if n == nil {
		return nil
	}
	if n.Split == nil {
		if n.BlockID.IsZero() || !keep(n.BlockID) {
			return nil
		}
		return &NodeRecord{BlockID: n.BlockID}
	}
	before, after := n.Split.Before.prune(keep), n.Split.After.prune(keep)
	if before == nil {
		return after
	}
	if after == nil {
		return before
	}
	split := *n.Split
	split.Before, split.After = before, after
	return &NodeRecord{Split: &split}
}

func (s *SplitRecord) direction() layout.SplitDirection {
	if s.Direction == "vertical" {
		return layout.Vertical
	}
	return layout.Horizontal
}

// ? Clean restore returns per-block and per-window failures without failing the whole session.
type RestoreReport struct {
	SkippedBlocks  []SkippedBlock
	SkippedWindows []SkippedWindow
}

type SkippedBlock struct {
	BlockID apitypes.BlockID
	Err     error
}

type SkippedWindow struct {
	WindowID apitypes.WindowID
	Err      error
}

func Restore(ctx context.Context, record *Record, options ...Option) (*Session, RestoreReport, error) {
	var report RestoreReport
	if record == nil {
		return nil, report, validationErrorf("session record is required")
	}
	if err := checkRecordVersion(record.Version); err != nil {
		return nil, report, err
	}
	s, err := newSession(record.SessionID, options...)
	if err != nil {
		return nil, report, err
	}
	if err := s.restoreLabels(record); err != nil {
		s.Close()
		return nil, report, err
	}
	for _, item := range record.Blocks {
		if _, err := s.restoreBlock(ctx, item); err != nil {
			report.SkippedBlocks = append(report.SkippedBlocks, SkippedBlock{item.BlockID, err})
		}
	}
	s.mu.Lock()
	for _, item := range record.Windows {
		if _, err := s.restoreWindow(item, len(s.windows)); err != nil {
			report.SkippedWindows = append(report.SkippedWindows, SkippedWindow{item.WindowID, err})
		}
	}
	for i, w := range s.windows {
		if w.id == record.ActiveWindowID {
			s.active = i
			break
		}
	}
	s.viewRevision = record.ViewRevision
	s.emitActiveWindowChangedLocked()
	s.mu.Unlock()
	s.reconcileFocus()
	if err := ctx.Err(); err != nil {
		s.Close()
		return nil, report, err
	}
	return s, report, nil
}

func (s *Session) restoreLabels(record *Record) error {
	label, err := normalizeLabel(record.Label)
	if err != nil {
		return err
	}
	defaultLabel, err := normalizeLabel(record.DefaultLabel)
	if err != nil {
		return err
	}
	if !defaultLabel.IsZero() {
		s.defaultLabel = defaultLabel
	}
	if label.IsZero() {
		label = s.defaultLabel
	}
	s.label = label
	return nil
}

func (s *Session) restoreBlock(ctx context.Context, item BlockRecord) (*Block, error) {
	if item.BlockID.IsZero() {
		return nil, validationErrorf("block_id is required")
	}
	return s.RegisterBlock(ctx, item)
}

// ? Native restores distinguish fresh creation and multiple SDK restore capabilities.
func restoreFromCreator(ctx context.Context, factory BlockFactory, item BlockRecord) (BlockImplementation, error) {
	return callRestore(ctx, factory, item)
}

func callRestore(ctx context.Context, factory BlockFactory, item BlockRecord) (impl BlockImplementation, err error) {
	defer func() {
		if value := recover(); value != nil {
			err = &PanicError{Value: value, Stack: debug.Stack()}
		}
	}()
	return factory(ctx, item)
}

type recordIDs struct {
	session *Session
	window  *Window
	layers  map[apitypes.LayerID]layout.LayerID
}

func (ids *recordIDs) split(id apitypes.SplitID) layout.SplitID {
	ids.session.nextSplitID++
	if id.IsZero() {
		id = apitypes.NewSplitID()
	}
	next := ids.session.nextSplitID
	ids.window.splitIDs[next] = id
	return next
}

func (ids *recordIDs) layer(id apitypes.LayerID, internal layout.LayerID) {
	if id.IsZero() {
		id = apitypes.NewLayerID()
	}
	ids.window.layerIDs[internal] = id
	ids.layers[id] = internal
}

// ? Numeric IDs are reassigned while persistent typed IDs are retained.
func (s *Session) restoreWindow(item WindowRecord, index int) (*Window, error) {
	if err := s.windowLimitErrLocked(); err != nil {
		return nil, err
	}
	if item.WindowID.IsZero() || slices.ContainsFunc(s.windows, func(w *Window) bool { return w.id == item.WindowID }) {
		return nil, validationErrorf("invalid or duplicate window_id")
	}
	w := &Window{id: item.WindowID, label: item.Label, maxPanes: s.maxPanesPerWindow, layerIDs: make(map[layout.LayerID]apitypes.LayerID),
		splitIDs: make(map[layout.SplitID]apitypes.SplitID), lastFocused: make(map[layout.LayerID]apitypes.BlockID)}
	if w.label.IsZero() {
		w.label = defaultWindowLabel(w.id)
	}
	layers := make([]paneLayer, 0, len(item.Floating)+1)
	seen := make(map[apitypes.BlockID]bool)
	ids := recordIDs{session: s, window: w, layers: make(map[apitypes.LayerID]layout.LayerID)}
	for i, layer := range append([]LayerRecord{item.Tiled}, item.Floating...) {
		if i > int(^layout.LayerID(0)) {
			return nil, ErrLimitReached
		}
		root := layer.Root.prune(func(id apitypes.BlockID) bool {
			block := s.blocks[id]
			if block == nil || block.state != 0 || block.placement != blockDetached || seen[id] {
				return false
			}
			seen[id] = true
			return true
		})
		if root == nil && i > 0 {
			continue
		}
		internalID := layout.LayerID(i)
		result := paneLayer{ID: internalID}
		if layer.Rect != nil {
			result.Rect = layout.FloatingRect{X: layer.Rect.X, Y: layer.Rect.Y, W: layer.Rect.W, H: layer.Rect.H}
		}
		if layer.State == "minimized" {
			result.State = 1
		}
		rootTree, err := buildLayout(root, ids.split)
		if err != nil {
			return nil, err
		}
		result.Root = rootTree
		layers = append(layers, result)
		ids.layer(layer.LayerID, internalID)
		w.lastFocused[internalID] = layer.LastFocusedBlockID
	}
	if !w.insertLayoutCheckedLocked(layers) {
		return nil, ErrLimitReached
	}
	for _, id := range item.RecentLayerIDs {
		if internal, ok := ids.layers[id]; ok {
			w.recentLayers = append(w.recentLayers, internal)
		}
	}
	w.focusByIDLocked(item.FocusedBlockID)
	if seen[item.TiledZoomedBlockID] {
		w.tiledZoom = item.TiledZoomedBlockID
	}
	if item.Zoomed && seen[item.FocusedBlockID] {
		if w.focused.LayerID == 0 {
			w.tiledZoom = item.FocusedBlockID
		} else {
			w.floatingZoom = item.FocusedBlockID
		}
	}
	for id := range seen {
		s.blocks[id].placement = blockPlaced
	}
	s.insertWindowLocked(w, index)
	return w, nil
}

func buildLayout(root *NodeRecord, splitID func(apitypes.SplitID) layout.SplitID) (*paneTree, error) {
	if root == nil {
		return nil, nil
	}
	if root.Split == nil {
		return &paneTree{Value: root.BlockID}, nil
	}
	split := root.Split
	ratio, err := normalizedSplitRatio(split.Ratio)
	if err != nil {
		return nil, err
	}
	before, err := buildLayout(split.Before, splitID)
	if err != nil {
		return nil, err
	}
	after, err := buildLayout(split.After, splitID)
	if err != nil {
		return nil, err
	}
	return &paneTree{Split: &layout.TreeSplit[apitypes.BlockID]{ID: splitID(split.SplitID), Direction: split.direction(), Ratio: ratio, Before: before, After: after}}, nil
}

func (s *Session) reopenBlocks(ctx context.Context, entry closedPlacement) (*Window, error) {
	var reopened []apitypes.BlockID
	window, err := s.reopenWindow(ctx, entry, func(item BlockRecord) error {
		_, err := s.restoreBlock(ctx, item)
		return err
	}, &reopened, nil, true)
	if err != nil {
		s.abandonAdoption(reopened)
	}
	return window, err
}

func (s *Session) reopenWindow(ctx context.Context, entry closedPlacement, restore func(BlockRecord) error, reopened *[]apitypes.BlockID, landing func() (int, error), focus bool) (*Window, error) {
	for _, item := range entry.blocks {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if err := restore(item); err != nil {
			return nil, err
		}
		*reopened = append(*reopened, item.BlockID)
	}
	s.mu.Lock()
	if s.state != 0 {
		s.mu.Unlock()
		return nil, ErrSessionClosing
	}
	index := entry.index
	if landing != nil {
		var err error
		index, err = landing()
		if err != nil {
			s.mu.Unlock()
			return nil, err
		}
	}
	window, err := s.restoreWindow(entry.window, index)
	if err != nil {
		s.mu.Unlock()
		return nil, err
	}
	if focus {
		s.active = slices.Index(s.windows, window)
	}
	s.viewRevision++
	revision := s.viewRevision
	s.emitActiveWindowChangedLocked()
	s.mu.Unlock()
	s.reconcileFocusAndEmitViewChange(revision)
	return window, nil
}
