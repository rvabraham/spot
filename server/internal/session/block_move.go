package session

import (
	"slices"

	"github.com/rvabraham/spot/server/internal/layout"
	"github.com/rvabraham/spot/server/sdk/apitypes"
)

type MoveBlockResult struct {
	Created  apitypes.SplitID `json:"created_split_id"`
	Removed  apitypes.SplitID `json:"removed_split_id"`
	Revision uint64           `json:"revision"`
}

func (s *Session) MoveBlock(id, anchor apitypes.BlockID, options ...SplitOption) (MoveBlockResult, error) {
	config, err := applyMoveBlockOptions(options...)
	if err != nil {
		return MoveBlockResult{}, err
	}
	s.mu.Lock()
	result, err := s.moveBlockLocked(id, anchor, config)
	s.mu.Unlock()
	if err == nil {
		s.reconcileFocusAndEmitViewChange(result.Revision)
	}
	return result, err
}

func (s *Session) moveBlockLocked(id, anchor apitypes.BlockID, config splitConfig) (MoveBlockResult, error) {
	if id.IsZero() || anchor.IsZero() || id == anchor {
		return MoveBlockResult{}, validationErrorf("invalid block and anchor")
	}
	if s.state != 0 {
		return MoveBlockResult{}, ErrSessionClosing
	}
	block := s.blocks[id]
	target, ref, ok := s.blockPlacement(anchor)
	if block == nil || block.state != 0 || !ok {
		return MoveBlockResult{}, ErrBlockNotFound
	}
	source, old, _ := s.blockPlacement(id)
	if source == nil {
		return s.commitDetachedBlockMoveLocked(block, target, ref, anchor, config)
	}
	return s.commitBlockMoveLocked(block, source, target, old, ref, anchor, config)
}

func (s *Session) commitDetachedBlockMoveLocked(block *Block, target *Window, ref layout.PaneRef, anchor apitypes.BlockID, config splitConfig) (MoveBlockResult, error) {
	if block.placement != blockDetached {
		return MoveBlockResult{}, ErrPlacementChanged
	}
	return s.commitBlockMoveLocked(block, nil, target, layout.PaneRef{}, ref, anchor, config)
}

func (s *Session) commitBlockMoveLocked(block *Block, source, target *Window, old, ref layout.PaneRef, anchor apitypes.BlockID, config splitConfig) (MoveBlockResult, error) {
	id := block.id
	target.mu.Lock()
	defer target.mu.Unlock()
	if source != target {
		if err := target.validatePaneLimitLocked(1); err != nil {
			return MoveBlockResult{}, err
		}
		if source != nil {
			source.mu.Lock()
			defer source.mu.Unlock()
		}
	}
	targetTrees := target.layout.Trees()
	sourceTrees := targetTrees
	if source != nil && source != target {
		sourceTrees = source.layout.Trees()
	}
	var removed layout.SplitID
	var removedLayer bool
	if source != nil {
		for i, layer := range sourceTrees {
			if layer.ID == old.LayerID {
				removed, _ = parentSplitOf(layer.Root, id)
				sourceTrees[i].Root = withoutPane(layer.Root, id)
				if sourceTrees[i].Root == nil && old.LayerID != 0 {
					sourceTrees = slices.Delete(sourceTrees, i, i+1)
					removedLayer = true
				}
				break
			}
		}
		if source == target {
			targetTrees = sourceTrees
		}
	}
	fresh := s.nextSplitID + 1
	placed := false
	for _, layer := range targetTrees {
		if layer.ID == ref.LayerID {
			placed = splitPaneTree(layer.Root, anchor, id, fresh, config)
			break
		}
	}
	if !placed {
		return MoveBlockResult{}, ErrPlacementChanged
	}
	var newTarget, newSource layout.Layered[apitypes.BlockID]
	if !newTarget.SetTrees(targetTrees) || source != nil && source != target && !newSource.SetTrees(sourceTrees) {
		return MoveBlockResult{}, ErrLimitReached
	}
	result := MoveBlockResult{Created: apitypes.NewSplitID()}
	targetFocus, _ := target.focusedBlockLocked()
	var moveFocus bool
	if source != nil {
		sourceFocus, _ := source.focusedBlockLocked()
		moveFocus = sourceFocus == id
		if removed != 0 {
			result.Removed = source.splitIDs[removed]
			delete(source.splitIDs, removed)
		}
		if removedLayer {
			source.unregisterLayerLocked(old.LayerID)
		}
		if source != target {
			source.layout = newSource
			source.focusByIDLocked(sourceFocus)
			if source.layout.IsEmpty() {
				source.closing.Store(true)
				s.removeWindowForCloseLocked(source, nil)
			}
		}
	}
	target.layout = newTarget
	if moveFocus {
		targetFocus = id
		s.active = slices.Index(s.windows, target)
	}
	target.focusByIDLocked(targetFocus)
	block.placement = blockPlaced
	s.nextSplitID = fresh
	target.splitIDs[fresh] = result.Created
	s.viewRevision++
	result.Revision = s.viewRevision
	s.emitActiveWindowChangedLocked()
	return result, nil
}

type moveBlockOptionFunc func(*splitConfig) error

func (f moveBlockOptionFunc) applyMoveBlock(config *splitConfig) error { return f(config) }
func (f moveBlockOptionFunc) applySplit(config *splitConfig) error     { return f.applyMoveBlock(config) }

func WithMoveBlockDirection(direction layout.SplitDirection) SplitOption {
	return moveBlockOptionFunc(WithSplitDirection(direction).applySplit)
}

func WithMoveBlockSide(side layout.Side) SplitOption {
	return moveBlockOptionFunc(WithSplitSide(side).applySplit)
}

func WithMoveBlockRatio(ratio float64) SplitOption {
	return moveBlockOptionFunc(WithSplitRatio(ratio).applySplit)
}

func applyMoveBlockOptions(options ...SplitOption) (splitConfig, error) {
	return applySplitOptions(options...)
}

func parentSplitOf(tree *paneTree, id apitypes.BlockID) (layout.SplitID, bool) {
	if tree == nil || tree.Split == nil {
		return 0, false
	}
	split := tree.Split
	if split.Before.Split == nil && split.Before.Value == id || split.After.Split == nil && split.After.Value == id {
		return split.ID, true
	}
	if found, ok := parentSplitOf(split.Before, id); ok {
		return found, true
	}
	return parentSplitOf(split.After, id)
}
