package session

import (
	"maps"
	"slices"

	"github.com/rvabraham/spot/server/internal/layout"
	"github.com/rvabraham/spot/server/sdk/apitypes"
)

func (s *Session) MergeWindow(id, into apitypes.WindowID) (uint64, error) {
	if id.IsZero() || into.IsZero() || id == into {
		return 0, validationErrorf("select two different windows")
	}
	s.mu.Lock()
	revision, err := s.mergeWindowLocked(id, into)
	s.mu.Unlock()
	if err == nil {
		s.reconcileFocusAndEmitViewChange(revision)
	}
	return revision, err
}

func (s *Session) mergeWindowLocked(id, into apitypes.WindowID) (uint64, error) {
	if s.state != 0 {
		return 0, ErrSessionClosing
	}
	from := slices.IndexFunc(s.windows, func(w *Window) bool { return w.id == id })
	to := slices.IndexFunc(s.windows, func(w *Window) bool { return w.id == into })
	if from < 0 {
		return 0, &WindowNotFoundError{WindowID: id}
	}
	if to < 0 {
		return 0, &WindowNotFoundError{WindowID: into}
	}
	source, target := s.windows[from], s.windows[to]
	if source.closing.Load() || target.closing.Load() {
		return 0, ErrWindowClosing
	}
	source.mu.Lock()
	defer source.mu.Unlock()
	target.mu.Lock()
	defer target.mu.Unlock()
	if err := target.validatePaneLimitLocked(source.layout.Count()); err != nil {
		return 0, err
	}
	targetTrees, sourceTrees := target.layout.Trees(), source.layout.Trees()
	nextSplit := s.nextSplitID
	if targetTrees[0].Root == nil {
		targetTrees[0].Root = sourceTrees[0].Root
	} else if sourceTrees[0].Root != nil {
		nextSplit++
		targetTrees[0].Root = &paneTree{Split: &layout.TreeSplit[apitypes.BlockID]{
			ID: nextSplit, Direction: layout.Horizontal, Ratio: .5,
			Before: targetTrees[0].Root, After: sourceTrees[0].Root,
		}}
	}
	layerIDs := maps.Clone(target.layerIDs)
	var nextLayer layout.LayerID
	for _, layer := range sourceTrees[1:] {
		id := source.layerIDs[layer.ID]
		for {
			nextLayer++
			if _, used := layerIDs[nextLayer]; !used {
				break
			}
		}
		layer.ID = nextLayer
		layerIDs[nextLayer] = id
		targetTrees = append(targetTrees, layer)
	}
	var merged layout.Layered[apitypes.BlockID]
	if !merged.SetTrees(targetTrees) {
		return 0, ErrLimitReached
	}
	focused, _ := target.focusedBlockLocked()
	target.layout = merged
	target.layerIDs = layerIDs
	maps.Copy(target.splitIDs, source.splitIDs)
	target.reconcileSplitIDsLocked()
	target.tiledZoom = apitypes.BlockID{}
	target.floatingZoom = apitypes.BlockID{}
	target.focusByIDLocked(focused)
	source.closing.Store(true)
	s.removeWindowLocked(source)
	s.active = slices.Index(s.windows, target)
	s.nextSplitID = nextSplit
	s.viewRevision++
	s.emitActiveWindowChangedLocked()
	return s.viewRevision, nil
}
