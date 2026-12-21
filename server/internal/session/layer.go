package session

import (
	"slices"

	"github.com/rvabraham/spot/server/internal/layout"
	"github.com/rvabraham/spot/server/sdk/apitypes"
)

func (s *Session) resolveLayer(id apitypes.LayerID) (*Window, layout.LayerID, error) {
	if !id.IsZero() {
		for _, w := range s.windows {
			for layer, public := range w.layerIDs {
				if public == id {
					return w, layer, nil
				}
			}
		}
	}
	return nil, 0, validationErrorf("layer not found: %s", id)
}

func (s *Session) withResolvedLayerMutation(id apitypes.LayerID, mutate func(*Window, layout.LayerID) (bool, error)) (uint64, error) {
	s.mu.Lock()
	if s.state != 0 {
		s.mu.Unlock()
		return 0, ErrSessionClosing
	}
	w, layer, err := s.resolveLayer(id)
	if err != nil {
		s.mu.Unlock()
		return 0, err
	}
	w.mu.Lock()
	if err := s.revalidateLayerLocked(w, layer, id); err != nil {
		w.mu.Unlock()
		s.mu.Unlock()
		return 0, err
	}
	changed, err := mutate(w, layer)
	w.mu.Unlock()
	if changed {
		s.viewRevision++
		s.emitActiveWindowChangedLocked()
	}
	rev := s.viewRevision
	s.mu.Unlock()
	if changed {
		s.reconcileFocusAndEmitViewChange(rev)
	}
	return rev, err
}

func (s *Session) revalidateLayerLocked(w *Window, layer layout.LayerID, id apitypes.LayerID) error {
	if w.closing.Load() {
		return &windowClosedError{WindowID: w.id}
	}
	if w.layerIDs[layer] != id {
		return &LayerNotFoundError{LayerID: id}
	}
	return nil
}

func floatingLayerRect(w *Window, id layout.LayerID) (layout.FloatingRect, bool) {
	for _, layer := range w.layout.Trees() {
		if id != 0 && layer.ID == id {
			return layer.Rect, true
		}
	}
	return layout.FloatingRect{}, false
}

func (s *Session) ResizeLayer(id apitypes.LayerID, rect layout.FloatingRect) (uint64, error) {
	if !rect.Valid() {
		return 0, validationErrorf("invalid floating bounds")
	}
	return s.resizeResolvedLayer(id, rect)
}

func (s *Session) resizeResolvedLayer(id apitypes.LayerID, rect layout.FloatingRect) (uint64, error) {
	return s.withResolvedLayerMutation(id, func(w *Window, layer layout.LayerID) (bool, error) {
		current, ok := floatingLayerRect(w, layer)
		if !ok {
			return false, validationErrorf("floating layer required")
		}
		return current != rect && w.layout.SetFloatingRect(layer, rect), nil
	})
}

func (s *Session) RaiseLayer(id, relative apitypes.LayerID) (uint64, error) {
	return s.stackLayer(id, relative, true)
}
func (s *Session) LowerLayer(id, relative apitypes.LayerID) (uint64, error) {
	return s.stackLayer(id, relative, false)
}

func (s *Session) stackLayer(id, relative apitypes.LayerID, raise bool) (uint64, error) {
	return s.stackResolvedLayer(id, relative, raise)
}

func (s *Session) stackResolvedLayer(id, relative apitypes.LayerID, raise bool) (uint64, error) {
	return s.withResolvedLayerMutation(id, func(w *Window, layer layout.LayerID) (bool, error) {
		if layer == 0 {
			return false, validationErrorf("floating layer required")
		}
		if relative.IsZero() {
			if !layerStackChangeNeeded(w.layout.Trees(), layer, 0, raise) {
				return false, nil
			}
			if raise {
				return w.layout.Raise(layer), nil
			}
			return w.layout.Lower(layer), nil
		}
		target, other, err := s.resolveLayer(relative)
		if err != nil {
			return false, err
		}
		if target != w || other == 0 || other == layer {
			return false, validationErrorf("relative layer must be another floating layer in the same window")
		}
		if !layerStackChangeNeeded(w.layout.Trees(), layer, other, raise) {
			return false, nil
		}
		if raise {
			return w.layout.MoveAbove(layer, other), nil
		}
		return w.layout.MoveBelow(layer, other), nil
	})
}

func layerStackChangeNeeded(layers []paneLayer, layer, relative layout.LayerID, raise bool) bool {
	index := slices.IndexFunc(layers, func(tree paneLayer) bool { return tree.ID == layer })
	if index < 1 {
		return false
	}
	if relative == 0 {
		if raise {
			return index != len(layers)-1
		}
		return index != 1
	}
	other := slices.IndexFunc(layers, func(tree paneLayer) bool { return tree.ID == relative })
	if raise {
		return index != other+1
	}
	return index != other-1
}

func (s *Session) SetLayerState(id apitypes.LayerID, state apitypes.LayerState, focus bool) (uint64, error) {
	if state != "normal" && state != "minimized" || state == "minimized" && focus {
		return 0, validationErrorf("invalid layer state or focus")
	}
	return s.setResolvedLayerState(id, state, focus)
}

func (s *Session) setResolvedLayerState(id apitypes.LayerID, state apitypes.LayerState, focus bool) (uint64, error) {
	return s.withResolvedLayerMutation(id, func(w *Window, layer layout.LayerID) (bool, error) {
		if state == "minimized" {
			if layer == 0 {
				return false, validationErrorf("floating layer required")
			}
			return w.minimizeLayerLocked(layer), nil
		}
		if focus {
			return s.focusLayerLocked(w, layer)
		}
		for _, tree := range w.layout.Trees() {
			if tree.ID == layer && tree.State != layout.LayerNormal {
				return w.layout.SetFloatingState(layer, layout.LayerNormal), nil
			}
		}
		return false, nil
	})
}

func (s *Session) focusLayerLocked(w *Window, layer layout.LayerID) (bool, error) {
	ref, ok := w.blockRefLocked(w.lastFocused[layer])
	if !ok || ref.LayerID != layer {
		ok = false
		for _, p := range w.layout.Panes() {
			if p.LayerID == layer {
				ref, ok = p, true
				break
			}
		}
	}
	if !ok {
		return false, validationErrorf("layer has no panes")
	}
	index := slices.Index(s.windows, w)
	changed := w.focused != ref || s.active != index
	if layer != 0 {
		changed = w.layout.Raise(layer) || changed
	}
	for _, tree := range w.layout.Trees() {
		if tree.ID == layer && tree.State == layout.LayerMinimized {
			changed = true
			break
		}
	}
	w.recordFocusLocked(ref)
	s.active = index
	return changed, nil
}

func (w *Window) minimizeLayerLocked(layer layout.LayerID) bool {
	for _, tree := range w.layout.Trees() {
		if tree.ID == layer && tree.State == layout.LayerMinimized {
			return false
		}
	}
	if !w.layout.SetFloatingState(layer, layout.LayerMinimized) {
		return false
	}
	if w.focused.LayerID == layer {
		w.focusOutsideLayerLocked(layer)
	}
	return true
}

// ? Use the most recent visible layer before falling back to layout order.
func (w *Window) focusOutsideLayerLocked(exclude layout.LayerID) {
	if ref, ok := w.minimizedFocusLocked(exclude); ok {
		w.recordFocusLocked(ref)
		return
	}
	w.focused = layout.PaneRef{Handle: ^layout.Handle(0)}
	w.settleZoomLocked()
}

func (w *Window) minimizedFocusLocked(exclude layout.LayerID) (layout.PaneRef, bool) {
	trees := w.layout.Trees()
	if ref, ok := w.recentPaneLocked(trees, w.recentLayers, exclude); ok {
		return ref, true
	}
	var order []layout.LayerID
	for _, tree := range trees {
		order = append(order, tree.ID)
	}
	return w.recentPaneLocked(trees, order, exclude)
}

func (w *Window) recentPaneLocked(trees []paneLayer, order []layout.LayerID, exclude layout.LayerID) (layout.PaneRef, bool) {
	for _, layer := range order {
		if layer == exclude || !slices.ContainsFunc(trees, func(t paneLayer) bool { return t.ID == layer && t.State == layout.LayerNormal }) {
			continue
		}
		if ref, ok := w.layerPaneLocked(layer); ok {
			return ref, true
		}
	}
	return layout.PaneRef{}, false
}

func (w *Window) layerPaneLocked(layer layout.LayerID) (layout.PaneRef, bool) {
	if ref, ok := w.blockRefLocked(w.lastFocused[layer]); ok && ref.LayerID == layer {
		return ref, true
	}
	for _, p := range w.layout.Panes() {
		if p.LayerID == layer {
			return p, true
		}
	}
	return layout.PaneRef{}, false
}

func (s *Session) FloatBlock(id apitypes.BlockID, rect layout.FloatingRect) (apitypes.LayerID, uint64, error) {
	if !rect.Valid() {
		return apitypes.LayerID{}, 0, validationErrorf("invalid floating bounds")
	}
	return s.commitFloatBlock(id, rect)
}

func (s *Session) commitFloatBlock(id apitypes.BlockID, rect layout.FloatingRect) (apitypes.LayerID, uint64, error) {
	s.mu.Lock()
	if s.state != 0 {
		s.mu.Unlock()
		return apitypes.LayerID{}, 0, ErrSessionClosing
	}
	w, ref, ok := s.blockPlacement(id)
	if !ok {
		s.mu.Unlock()
		return apitypes.LayerID{}, 0, ErrBlockNotFound
	}
	if ref.LayerID != 0 {
		s.mu.Unlock()
		return apitypes.LayerID{}, 0, validationErrorf("block is already floating")
	}
	w.mu.Lock()
	focused, _ := w.focusedBlockLocked()
	fresh, ok := w.layout.Float(ref, rect)
	if !ok {
		w.mu.Unlock()
		s.mu.Unlock()
		return apitypes.LayerID{}, 0, ErrLimitReached
	}
	public := w.registerLayerLocked(fresh.LayerID)
	w.reconcileSplitIDsLocked()
	w.focusByIDLocked(focused)
	w.mu.Unlock()
	s.viewRevision++
	rev := s.viewRevision
	s.mu.Unlock()
	s.reconcileFocusAndEmitViewChange(rev)
	return public, rev, nil
}

type layerConfig struct {
	window apitypes.WindowID
	focus  bool
}

type LayerOption interface{ applyLayer(*layerConfig) }
type layerOptionFunc func(*layerConfig)

func (f layerOptionFunc) applyLayer(c *layerConfig) { f(c) }

func WithLayerWindow(id apitypes.WindowID) LayerOption {
	return layerOptionFunc(func(c *layerConfig) { c.window = id })
}

func WithLayerFocus(focus bool) LayerOption {
	return layerOptionFunc(func(c *layerConfig) { c.focus = focus })
}

func applyLayerOptions(options ...LayerOption) layerConfig {
	var c layerConfig
	for _, option := range options {
		if option != nil {
			option.applyLayer(&c)
		}
	}
	return c
}

func (s *Session) NewLayer(windowID apitypes.WindowID, rect layout.FloatingRect, root *NodeRecord, focus bool) (apitypes.LayerID, uint64, error) {
	return s.NewLayerWithOptions(rect, root, WithLayerWindow(windowID), WithLayerFocus(focus))
}

func (s *Session) NewLayerWithOptions(rect layout.FloatingRect, root *NodeRecord, options ...LayerOption) (apitypes.LayerID, uint64, error) {
	if root == nil || !rect.Valid() {
		return apitypes.LayerID{}, 0, validationErrorf("invalid floating layout or bounds")
	}
	s.mu.Lock()
	config := applyLayerOptions(options...)
	id, rev, err := s.commitNewLayer(config.window, rect, root, config.focus)
	s.mu.Unlock()
	if err == nil {
		s.reconcileFocusAndEmitViewChange(rev)
	}
	return id, rev, err
}

func (s *Session) commitNewLayer(windowID apitypes.WindowID, rect layout.FloatingRect, root *NodeRecord, focus bool) (apitypes.LayerID, uint64, error) {
	if s.state != 0 {
		return apitypes.LayerID{}, 0, ErrSessionClosing
	}
	w, err := s.newLayerWindow(windowID)
	if err != nil {
		return apitypes.LayerID{}, 0, err
	}
	index := slices.Index(s.windows, w)
	w.mu.Lock()
	defer w.mu.Unlock()
	seen := make(map[apitypes.BlockID]bool)
	var first apitypes.BlockID
	if !root.walk(func(id apitypes.BlockID) bool {
		b := s.blocks[id]
		if b == nil || b.state != 0 || b.placement != blockDetached || seen[id] {
			return false
		}
		seen[id] = true
		if first.IsZero() {
			first = id
		}
		return true
	}) {
		return apitypes.LayerID{}, 0, ErrPlacementChanged
	}
	if err := w.validatePaneLimitLocked(len(seen)); err != nil {
		return apitypes.LayerID{}, 0, err
	}
	nextID := s.nextSplitID
	splitIDs := make(map[layout.SplitID]apitypes.SplitID)
	tree, err := buildLayout(root, func(public apitypes.SplitID) layout.SplitID {
		nextID++
		if public.IsZero() {
			public = apitypes.NewSplitID()
		}
		splitIDs[nextID] = public
		return nextID
	})
	if err != nil {
		return apitypes.LayerID{}, 0, err
	}
	fresh := w.layout.Clone()
	ref, ok := fresh.AddFloating(rect, first)
	if !ok {
		return apitypes.LayerID{}, 0, ErrLimitReached
	}
	layers := fresh.Trees()
	layers[len(layers)-1].Root = tree
	if !fresh.SetTrees(layers) {
		return apitypes.LayerID{}, 0, ErrLimitReached
	}
	focused, _ := w.focusedBlockLocked()
	w.layout = fresh
	id := w.registerLayerLocked(ref.LayerID)
	for internal, public := range splitIDs {
		w.splitIDs[internal] = public
	}
	s.nextSplitID = nextID
	for block := range seen {
		s.blocks[block].placement = blockPlaced
	}
	if focus {
		focused = first
		s.active = index
	}
	w.focusByIDLocked(focused)
	s.viewRevision++
	s.emitActiveWindowChangedLocked()
	return id, s.viewRevision, nil
}

func (s *Session) newLayerWindow(windowID apitypes.WindowID) (*Window, error) {
	if windowID.IsZero() {
		return s.activeWindowOrErrLocked()
	}
	for _, w := range s.windows {
		if w.id == windowID {
			return w, nil
		}
	}
	return nil, ErrWindowNotFound
}

func (s *Session) CloseLayer(id apitypes.LayerID) (uint64, error) {
	s.mu.Lock()
	if s.state != 0 {
		s.mu.Unlock()
		return 0, ErrSessionClosing
	}
	w, layer, err := s.resolveLayer(id)
	if err != nil {
		s.mu.Unlock()
		return 0, err
	}
	if layer == 0 {
		s.mu.Unlock()
		return 0, validationErrorf("floating layer required")
	}
	return s.closeResolvedLayer(w, layer)
}

func (s *Session) closeResolvedLayer(w *Window, layer layout.LayerID) (uint64, error) {
	var err error
	w.mu.Lock()
	ids := w.removeFloatingLayerLocked(layer)
	w.mu.Unlock()
	closing := s.closeBlocksLocked(s.selectClosingLocked(ids))
	s.viewRevision++
	rev := s.viewRevision
	if w.layout.IsEmpty() {
		w.closing.Store(true)
		s.removeWindowForCloseLocked(w, nil)
		s.emitActiveWindowChangedLocked()
	}
	s.mu.Unlock()
	s.reconcileFocusAndEmitViewChange(rev)
	err = closing.free()
	return rev, err
}

func (w *Window) removeFloatingLayerLocked(layer layout.LayerID) []apitypes.BlockID {
	var ids []apitypes.BlockID
	for _, ref := range w.layout.Panes() {
		if ref.LayerID != layer {
			continue
		}
		id, _ := w.layout.Resolve(ref)
		ids = append(ids, id)
	}
	w.layout.RemoveLayer(layer)
	w.unregisterLayerLocked(layer)
	w.reconcileSplitIDsLocked()
	if w.focused.LayerID == layer {
		w.focusOutsideLayerLocked(layer)
	}
	return ids
}
