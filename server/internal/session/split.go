package session

import (
	"github.com/rvabraham/spot/server/internal/layout"
	"github.com/rvabraham/spot/server/sdk/apitypes"
)

type Anchor interface {
	matchesLocked(*Window, layout.Node[apitypes.BlockID]) bool
	resolveLocked(*Session, *Window) (layout.PaneRef, error)
	window(*Session) (*Window, error)
}

type SplitOption interface {
	applySplit(*splitConfig) error
}

type splitConfig struct {
	anchor    Anchor
	direction layout.SplitDirection
	side      layout.Side
	ratio     float64
	focus     bool
}

func (config *splitConfig) validate() error {
	if config.direction != layout.Horizontal && config.direction != layout.Vertical {
		return validationErrorf("invalid split direction %q", config.direction)
	}
	if config.side != layout.Before && config.side != layout.After {
		return validationErrorf("invalid split side %q", config.side)
	}
	ratio, err := normalizedSplitRatio(config.ratio)
	if err != nil {
		return err
	}
	config.ratio = ratio
	return nil
}

type splitOptionFunc func(*splitConfig) error

func (f splitOptionFunc) applySplit(config *splitConfig) error {
	return f(config)
}

func WithSplitAnchor(anchor Anchor) SplitOption {
	return splitOptionFunc(func(config *splitConfig) error {
		config.anchor = anchor
		return nil
	})
}

func WithSplitDirection(direction layout.SplitDirection) SplitOption {
	return splitOptionFunc(func(config *splitConfig) error {
		config.direction = direction
		return nil
	})
}

func WithSplitSide(side layout.Side) SplitOption {
	return splitOptionFunc(func(config *splitConfig) error {
		config.side = side
		return nil
	})
}

func WithSplitRatio(ratio float64) SplitOption {
	return splitOptionFunc(func(config *splitConfig) error {
		config.ratio = ratio
		return nil
	})
}

func WithSplitFocus() SplitOption {
	return splitOptionFunc(func(config *splitConfig) error {
		config.focus = true
		return nil
	})
}

func applySplitOptions(options ...SplitOption) (splitConfig, error) {
	config := splitConfig{side: layout.After}
	for _, option := range options {
		if option != nil {
			if err := option.applySplit(&config); err != nil {
				return splitConfig{}, asValidationError(err)
			}
		}
	}
	if err := config.validate(); err != nil {
		return splitConfig{}, err
	}
	return config, nil
}

func (s *Session) ResizeSplit(windowID apitypes.WindowID, id apitypes.SplitID, ratio float64) (uint64, error) {
	ratio, err := normalizedSplitRatio(ratio)
	if err != nil {
		return 0, err
	}
	s.mu.Lock()
	if s.state != 0 {
		s.mu.Unlock()
		return 0, ErrSessionClosing
	}
	var window *Window
	for _, candidate := range s.windows {
		if candidate.id == windowID {
			window = candidate
			break
		}
	}
	if window == nil {
		s.mu.Unlock()
		return 0, &WindowNotFoundError{WindowID: windowID}
	}
	window.mu.Lock()
	layers := window.layout.Trees()
	var match *layout.TreeSplit[apitypes.BlockID]
	var search func(*paneTree)
	search = func(node *paneTree) {
		if node == nil || node.Split == nil || match != nil {
			return
		}
		if window.splitIDs[node.Split.ID] == id {
			match = node.Split
			return
		}
		search(node.Split.Before)
		search(node.Split.After)
	}
	for _, layer := range layers {
		search(layer.Root)
	}
	if match == nil {
		window.mu.Unlock()
		s.mu.Unlock()
		// ? The public split lookup error is not yet modeled.
		return 0, validationErrorf("split %s not found", id)
	}
	changed := match.Ratio != ratio
	if changed {
		match.Ratio = ratio
		window.layout.SetTrees(layers)
		s.viewRevision++
	}
	revision := s.viewRevision
	window.mu.Unlock()
	s.mu.Unlock()
	if changed {
		s.emitEvent(apitypes.SessionViewChanged{Revision: revision})
	}
	return revision, nil
}

// arm64: 0x1006e1a80 returns the ratio in d0 and the error in x0/x1.
func normalizedSplitRatio(ratio float64) (float64, error) {
	if ratio == 0 {
		return 0.5, nil
	}
	if ratio > 0 && ratio < 1 {
		return ratio, nil
	}
	return 0, validationErrorf("split ratio must be greater than 0 and less than 1")
}

func (s *Session) ResizePane(before, after apitypes.BlockID, direction layout.SplitDirection, ratio float64) (uint64, error) {
	if err := validateResizeSplit(before, after, ratio); err != nil {
		return 0, err
	}
	s.mu.Lock()
	if s.state != 0 {
		s.mu.Unlock()
		return 0, ErrSessionClosing
	}
	w, a, ok := s.blockPlacement(before)
	other, b, found := s.blockPlacement(after)
	if !ok || !found {
		s.mu.Unlock()
		return 0, ErrBlockNotFound
	}
	if w != other || a.LayerID != b.LayerID {
		s.mu.Unlock()
		return 0, validationErrorf("panes must share a layer")
	}
	w.mu.Lock()
	err := w.resizePaneLocked(a.LayerID, before, after, direction, ratio)
	w.mu.Unlock()
	if err != nil {
		s.mu.Unlock()
		return 0, err
	}
	s.viewRevision++
	rev := s.viewRevision
	s.mu.Unlock()
	s.emitEvent(apitypes.SessionViewChanged{Revision: rev})
	return rev, nil
}

func validateResizeSplit(before, after apitypes.BlockID, ratio float64) error {
	if before.IsZero() || after.IsZero() || before == after || !(ratio > 0 && ratio < 1) {
		return validationErrorf("invalid pane border or ratio")
	}
	return nil
}

func (w *Window) resizePaneLocked(layerID layout.LayerID, before, after apitypes.BlockID, direction layout.SplitDirection, ratio float64) error {
	layers := w.layout.Trees()
	var match *layout.TreeSplit[apitypes.BlockID]
	for _, layer := range layers {
		if layer.ID == layerID {
			match = paneBorder(layer.Root, before, after, direction)
			break
		}
	}
	if match == nil {
		return validationErrorf("pane border not found")
	}
	match.Ratio = ratio
	w.layout.SetTrees(layers)
	return nil
}

func paneBorder(node *paneTree, before, after apitypes.BlockID, direction layout.SplitDirection) *layout.TreeSplit[apitypes.BlockID] {
	var match *layout.TreeSplit[apitypes.BlockID]
	var walk func(*paneTree) (bool, bool)
	walk = func(n *paneTree) (bool, bool) {
		if n == nil {
			return false, false
		}
		if n.Split == nil {
			return n.Value == before, n.Value == after
		}
		leftBefore, leftAfter := walk(n.Split.Before)
		rightBefore, rightAfter := walk(n.Split.After)
		if leftBefore && rightAfter && n.Split.Direction == direction {
			match = n.Split
		}
		return leftBefore || rightBefore, leftAfter || rightAfter
	}
	walk(node)
	return match
}
