package session

import (
	"context"
	"slices"

	"github.com/rvabraham/spot/server/internal/layout"
	"github.com/rvabraham/spot/server/sdk/apitypes"
)

type paneTree = layout.Tree[apitypes.BlockID]
type paneLayer = layout.LayerTree[apitypes.BlockID]

// ? A clean undo landing retains a window record and any blocks removed with it.
type closedPlacement struct {
	window WindowRecord
	index  int
	blocks []BlockRecord
}

// ? Clean window assembly from a block ID; Spot stages attachments before publication.
func (s *Session) NewWindow(id apitypes.BlockID, options ...WindowOption) (*Window, error) {
	windowID := apitypes.NewWindowID()
	config, err := applyWindowOptions(windowID, options...)
	if err != nil {
		return nil, err
	}
	s.mu.Lock()
	if s.state != 0 {
		s.mu.Unlock()
		return nil, ErrSessionClosing
	}
	if err := s.windowLimitErrLocked(); err != nil {
		s.mu.Unlock()
		return nil, err
	}
	window := &Window{id: windowID, label: config.label, maxPanes: s.maxPanesPerWindow,
		lastFocused: make(map[layout.LayerID]apitypes.BlockID)}
	if !id.IsZero() {
		block := s.blocks[id]
		if block == nil || block.state != 0 {
			s.mu.Unlock()
			return nil, ErrBlockNotFound
		}
		if block.placement != blockDetached {
			s.mu.Unlock()
			return nil, ErrPlacementChanged
		}
		window.insertLayoutLocked([]paneLayer{{Root: &paneTree{Value: id}}})
		window.restoreFocusLocked(id, layout.PaneRef{})
		block.placement = blockPlaced
	}
	trees := window.layout.Trees()
	window.layerIDs = newWindowLayerIDs(trees)
	window.splitIDs = newWindowSplitIDs(trees, nil)
	revision := s.publishWindow(window, config.focus)
	s.mu.Unlock()
	s.reconcileFocusAndEmitViewChange(revision)
	return window, nil
}

// ? The fixture publishes an already-assembled window under the session lock.
func (s *Session) publishWindow(window *Window, focus bool) uint64 {
	s.insertWindowLocked(window, len(s.windows))
	if focus {
		s.active = len(s.windows) - 1
	}
	s.viewRevision++
	s.emitActiveWindowChangedLocked()
	return s.viewRevision
}

// ? Assemble a complete layout from detached blocks before publishing the window.
func (s *Session) NewWindowLayout(root *NodeRecord, options ...WindowOption) (*Window, uint64, error) {
	id := apitypes.NewWindowID()
	config, err := applyWindowOptions(id, options...)
	if err != nil {
		return nil, 0, err
	}
	s.mu.Lock()
	if s.state != 0 {
		s.mu.Unlock()
		return nil, 0, ErrSessionClosing
	}
	seen := make(map[apitypes.BlockID]bool)
	if !root.walk(func(id apitypes.BlockID) bool {
		b := s.blocks[id]
		if b == nil || b.state != 0 || b.placement != blockDetached || seen[id] {
			return false
		}
		seen[id] = true
		return true
	}) {
		s.mu.Unlock()
		return nil, 0, ErrPlacementChanged
	}
	window, err := s.restoreWindow(WindowRecord{WindowID: id, Label: config.label, Tiled: LayerRecord{Root: root}}, len(s.windows))
	if err != nil {
		s.mu.Unlock()
		return nil, 0, err
	}
	if config.focus {
		s.active = len(s.windows) - 1
	}
	s.viewRevision++
	rev := s.viewRevision
	s.emitActiveWindowChangedLocked()
	s.mu.Unlock()
	s.reconcileFocusAndEmitViewChange(rev)
	return window, rev, nil
}

// DiscardBlock closes a staged block without adding a user-visible undo entry.
func (s *Session) DiscardBlock(id apitypes.BlockID) error { return s.closeBlock(id, false) }

func (s *Session) blockPlacement(id apitypes.BlockID) (*Window, layout.PaneRef, bool) {
	for _, window := range s.windows {
		for _, ref := range window.layout.Panes() {
			if candidate, _ := window.layout.Resolve(ref); candidate == id {
				return window, ref, true
			}
		}
	}
	return nil, layout.PaneRef{}, false
}

func (s *Session) DetachBlock(id apitypes.BlockID) (uint64, error) {
	s.mu.Lock()
	if s.state != 0 {
		s.mu.Unlock()
		return 0, ErrSessionClosing
	}
	err := s.detachBlockStateErrLocked(id)
	if err != nil {
		s.mu.Unlock()
		return s.detachBlockRaceResult(id, err)
	}
	if !s.removeBlockFromWindowsLocked(id, false) {
		s.mu.Unlock()
		return 0, &BlockPlacementError{BlockID: id}
	}
	s.blocks[id].placement = blockDetached
	revision := s.viewRevision
	s.mu.Unlock()
	s.reconcileFocusAndEmitViewChange(revision)
	return revision, nil
}

func withoutPane(tree *paneTree, id apitypes.BlockID) *paneTree {
	if tree == nil {
		return nil
	}
	if tree.Split == nil {
		if tree.Value == id {
			return nil
		}
		return tree
	}
	split := tree.Split
	split.Before, split.After = withoutPane(split.Before, id), withoutPane(split.After, id)
	if split.Before == nil {
		return split.After
	}
	if split.After == nil {
		return split.Before
	}
	return tree
}

func (s *Session) removeBlockFromWindowsLocked(id apitypes.BlockID, dockLastFloat bool) bool {
	window, _, ok := s.blockPlacement(id)
	if !ok {
		return false
	}
	window.mu.Lock()
	defer window.mu.Unlock()
	if !window.removeBlockPlacementLocked(id, dockLastFloat) {
		return false
	}
	if window.tiledZoom == id {
		window.tiledZoom = apitypes.BlockID{}
	}
	if window.floatingZoom == id {
		window.floatingZoom = apitypes.BlockID{}
	}
	s.viewRevision++
	return true
}

func (s *Session) NewSplit(anchor, id apitypes.BlockID, options ...SplitOption) (uint64, error) {
	_, rev, err := s.SplitBlock(anchor, id, options...)
	return rev, err
}

func (s *Session) SplitBlock(anchor, id apitypes.BlockID, options ...SplitOption) (apitypes.SplitID, uint64, error) {
	config, err := applySplitOptions(options...)
	if err != nil {
		return apitypes.SplitID{}, 0, err
	}
	return s.commitNewSplit(anchor, id, config)
}

func (s *Session) commitNewSplit(anchor, id apitypes.BlockID, config splitConfig) (apitypes.SplitID, uint64, error) {
	s.mu.Lock()
	if s.state != 0 {
		s.mu.Unlock()
		return apitypes.SplitID{}, 0, ErrSessionClosing
	}
	if config.anchor == nil {
		config.anchor = BlockAnchor(anchor)
	}
	window, err := config.anchor.window(s)
	block := s.blocks[id]
	switch {
	case err != nil:
		s.mu.Unlock()
		return apitypes.SplitID{}, 0, err
	case block == nil || block.state != 0:
		s.mu.Unlock()
		return apitypes.SplitID{}, 0, ErrBlockNotFound
	case block.placement != blockDetached || window.closing.Load():
		s.mu.Unlock()
		return apitypes.SplitID{}, 0, ErrPlacementChanged
	}
	window.mu.Lock()
	ref, err := config.anchor.resolveLocked(s, window)
	if err != nil {
		window.mu.Unlock()
		s.mu.Unlock()
		return apitypes.SplitID{}, 0, err
	}
	if err := window.validatePaneLimitLocked(1); err != nil {
		window.mu.Unlock()
		s.mu.Unlock()
		return apitypes.SplitID{}, 0, err
	}
	layers := window.layout.Trees()
	splitID := s.nextSplitID + 1
	for _, layer := range layers {
		if layer.ID == ref.LayerID {
			if !splitPaneTreeAtAnchor(layer.Root, window, config.anchor, id, splitID, config) {
				window.mu.Unlock()
				s.mu.Unlock()
				return apitypes.SplitID{}, 0, ErrPlacementChanged
			}
			break
		}
	}
	focused, _ := window.layout.Resolve(window.focused)
	if !window.layout.SetTrees(layers) {
		window.mu.Unlock()
		s.mu.Unlock()
		return apitypes.SplitID{}, 0, ErrLimitReached
	}
	s.nextSplitID = splitID
	publicID := apitypes.NewSplitID()
	window.splitIDs[splitID] = publicID
	if config.focus {
		focused = id
		s.active = slices.Index(s.windows, window)
	}
	window.focusByIDLocked(focused)
	block.placement = blockPlaced
	window.mu.Unlock()
	s.viewRevision++
	revision := s.viewRevision
	s.emitActiveWindowChangedLocked()
	s.mu.Unlock()
	s.reconcileFocusAndEmitViewChange(revision)
	return publicID, revision, nil
}

func splitPaneTreeAtAnchor(node *paneTree, window *Window, anchor Anchor, id apitypes.BlockID, splitID layout.SplitID, config splitConfig) bool {
	if node == nil {
		return false
	}
	var candidate layout.Node[apitypes.BlockID] = layout.Leaf[apitypes.BlockID]{Value: node.Value}
	if node.Split != nil {
		candidate = layout.Split{ID: node.Split.ID, Ratio: node.Split.Ratio}
	}
	if !anchor.matchesLocked(window, candidate) {
		return node.Split != nil && (splitPaneTreeAtAnchor(node.Split.Before, window, anchor, id, splitID, config) ||
			splitPaneTreeAtAnchor(node.Split.After, window, anchor, id, splitID, config))
	}
	existing, fresh := *node, paneTree{Value: id}
	before, after := &existing, &fresh
	if config.side == layout.Before {
		before, after = after, before
	}
	*node = paneTree{Split: &layout.TreeSplit[apitypes.BlockID]{ID: splitID, Direction: config.direction, Ratio: config.ratio, Before: before, After: after}}
	return true
}

func splitPaneTree(node *paneTree, anchor, id apitypes.BlockID, splitID layout.SplitID, config splitConfig) bool {
	if node == nil {
		return false
	}
	if node.Split != nil {
		return splitPaneTree(node.Split.Before, anchor, id, splitID, config) ||
			splitPaneTree(node.Split.After, anchor, id, splitID, config)
	}
	if node.Value != anchor {
		return false
	}
	before, after := &paneTree{Value: anchor}, &paneTree{Value: id}
	if config.side == layout.Before {
		before, after = after, before
	}
	node.Split = &layout.TreeSplit[apitypes.BlockID]{ID: splitID, Direction: config.direction, Ratio: config.ratio, Before: before, After: after}
	return true
}

func (s *Session) CloseWindow(id apitypes.WindowID, recent ...FocusPlace) (uint64, error) {
	s.mu.Lock()
	closed, blocks, err := s.takeWindow(id, recent)
	if err != nil {
		s.mu.Unlock()
		return 0, err
	}
	s.recordUndo(closed.entry)
	revision := s.viewRevision
	s.mu.Unlock()
	_ = blocks.free()
	s.reconcileFocusAndEmitViewChange(revision)
	return revision, nil
}

func (s *Session) takeWindow(id apitypes.WindowID, recent []FocusPlace) (*TransferredWindow, *closingBlocks, error) {
	if s.state != 0 {
		return nil, nil, ErrSessionClosing
	}
	index := slices.IndexFunc(s.windows, func(w *Window) bool { return w.id == id })
	if index < 0 {
		return nil, nil, &WindowNotFoundError{WindowID: id}
	}
	window := s.windows[index]
	window.closing.Store(true)
	tab, blocks := s.holdClosedTab(window, index)
	t := &TransferredWindow{from: s, wasActive: index == s.active, entry: tab.closedPlacement}
	if index+1 < len(s.windows) {
		t.next = s.windows[index+1].id
	}
	closing := s.closeBlocksLocked(blocks)
	s.removeWindowForCloseLocked(window, recent)
	s.viewRevision++
	s.emitActiveWindowChangedLocked()
	return t, closing, nil
}

// ? Spot uses client-owned undo managers; the clean session retains a local close stack.
func (s *Session) undoClose(ctx context.Context) (*Window, error) {
	s.mu.Lock()
	if s.state != 0 {
		s.mu.Unlock()
		return nil, ErrSessionClosing
	}
	if len(s.undo) == 0 {
		s.mu.Unlock()
		return nil, validationErrorf("nothing to undo")
	}
	entry := s.dropUndo()
	s.mu.Unlock()
	window, err := s.undoCloseWindow(ctx, entry)
	if err != nil {
		s.mu.Lock()
		if s.state == 0 {
			s.recordUndo(entry)
		}
		s.mu.Unlock()
	}
	return window, err
}

func (s *Session) UndoClose(ctx context.Context) (*Window, error) { return s.undoClose(ctx) }
