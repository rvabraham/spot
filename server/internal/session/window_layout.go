package session

import (
	"slices"

	"github.com/rvabraham/spot/server/internal/layout"
	"github.com/rvabraham/spot/server/sdk/apitypes"
)

func (w *Window) removeBlockPlacementLocked(id apitypes.BlockID, dockLastFloat bool) bool {
	ref, ok := w.blockRefLocked(id)
	return ok && w.removeBlockRefLocked(id, ref, dockLastFloat)
}

func (w *Window) removeBlockRefLocked(id apitypes.BlockID, ref layout.PaneRef, dockLastFloat bool) bool {
	focused, _ := w.focusedBlockLocked()
	layers := w.layout.Trees()
	for i := range layers {
		if layers[i].ID != ref.LayerID {
			continue
		}
		layers[i].Root = withoutPane(layers[i].Root, id)
		if layers[i].ID != 0 && layers[i].Root == nil {
			w.unregisterLayerLocked(layers[i].ID)
			layers = slices.Delete(layers, i, i+1)
		}
		break
	}
	var docked layout.LayerID
	if dockLastFloat && ref.LayerID == 0 && len(layers) == 2 && layers[0].Root == nil && layers[1].State != layout.LayerMinimized {
		docked = layers[1].ID
		layers[0].Root = layers[1].Root
		layers = layers[:1]
	}
	if !w.insertLayoutLocked(layers) {
		return false
	}
	if docked != 0 {
		w.unregisterLayerLocked(docked)
	}
	w.reconcileSplitIDsLocked()
	w.focusByIDLocked(focused)
	return true
}

func (w *Window) insertLayoutCheckedLocked(layers []paneLayer) bool {
	var candidate layout.Layered[apitypes.BlockID]
	if !candidate.SetTrees(layers) || w.maxPanes > 0 && candidate.Count() > w.maxPanes {
		return false
	}
	w.layout = candidate
	return true
}

func (w *Window) insertLayoutLocked(layers []paneLayer) bool {
	return w.layout.SetTrees(layers)
}

func (w *Window) splitRefLocked(id apitypes.SplitID) (layout.PaneRef, bool) {
	if id.IsZero() {
		return layout.PaneRef{}, false
	}
	for _, layer := range w.layout.Trees() {
		if layer.Root == nil {
			continue
		}
		var tiled layout.Tiled[apitypes.BlockID]
		if !tiled.SetTree(layer.Root) {
			continue
		}
		for handle, split := range tiled.Splits() {
			if w.splitIDs[split.ID] == id {
				return layout.PaneRef{LayerID: layer.ID, Handle: handle}, true
			}
		}
	}
	return layout.PaneRef{}, false
}

func (w *Window) blockRefHintLocked(id apitypes.BlockID, hint layout.PaneRef) (layout.PaneRef, bool) {
	if candidate, ok := w.layout.Resolve(hint); ok && candidate == id {
		return hint, true
	}
	return w.blockRefLocked(id)
}

func (w *Window) neighboringBlockIDLocked(ref layout.PaneRef) apitypes.BlockID {
	next, ok := w.layout.PreviousOrNext(ref)
	if !ok {
		return apitypes.BlockID{}
	}
	id, _ := w.layout.Resolve(next)
	return id
}

func (w *Window) restoreFocusLocked(id apitypes.BlockID, hint layout.PaneRef) {
	if ref, ok := w.blockRefHintLocked(id, hint); ok {
		w.recordFocusLocked(ref)
		return
	}
	w.focusByIDLocked(id)
}

func (w *Window) addFloatingLocked(rect layout.FloatingRect, id apitypes.BlockID) (layout.PaneRef, bool) {
	ref, ok := w.layout.AddFloating(rect, id)
	if ok {
		w.registerLayerLocked(ref.LayerID)
	}
	return ref, ok
}
