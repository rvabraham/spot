package session

import (
	"maps"
	"slices"
	"sync"
	"sync/atomic"

	"github.com/rvabraham/spot/server/internal/layout"
	"github.com/rvabraham/spot/server/sdk/apitypes"
)

type Window struct {
	closing      atomic.Bool
	mu           sync.RWMutex
	id           apitypes.WindowID
	maxPanes     int
	layerIDs     map[layout.LayerID]apitypes.LayerID
	splitIDs     map[layout.SplitID]apitypes.SplitID
	lastFocused  map[layout.LayerID]apitypes.BlockID
	recentLayers []layout.LayerID
	label        apitypes.Label
	layout       layout.Layered[apitypes.BlockID]
	focused      layout.PaneRef
	tiledZoom    apitypes.BlockID
	floatingZoom apitypes.BlockID
}

func newWindowLayerIDs(layers []paneLayer) map[layout.LayerID]apitypes.LayerID {
	ids := make(map[layout.LayerID]apitypes.LayerID, len(layers))
	for _, layer := range layers {
		ids[layer.ID] = apitypes.NewLayerID()
	}
	return ids
}

func newWindowSplitIDs(layers []paneLayer, previous map[layout.SplitID]apitypes.SplitID) map[layout.SplitID]apitypes.SplitID {
	ids := make(map[layout.SplitID]apitypes.SplitID)
	var visit func(*paneTree)
	visit = func(node *paneTree) {
		if node == nil || node.Split == nil {
			return
		}
		id := previous[node.Split.ID]
		if id.IsZero() {
			id = apitypes.NewSplitID()
		}
		ids[node.Split.ID] = id
		visit(node.Split.Before)
		visit(node.Split.After)
	}
	for _, layer := range layers {
		visit(layer.Root)
	}
	return ids
}

func (w *Window) reconcileSplitIDsLocked() {
	w.splitIDs = newWindowSplitIDs(w.layout.Trees(), w.splitIDs)
}

func (w *Window) registerLayerLocked(id layout.LayerID) apitypes.LayerID {
	layerID := apitypes.NewLayerID()
	w.layerIDs[id] = layerID
	return layerID
}

func (w *Window) unregisterLayerLocked(id layout.LayerID) {
	delete(w.layerIDs, id)
	delete(w.lastFocused, id)
	w.recentLayers = slices.DeleteFunc(w.recentLayers, func(recent layout.LayerID) bool {
		return recent == id
	})
}

func (w *Window) ID() apitypes.WindowID { return w.id }

func (w *Window) PaneCount() int {
	w.mu.RLock()
	defer w.mu.RUnlock()
	return w.layout.Count()
}

func (w *Window) Label() apitypes.Label {
	w.mu.RLock()
	defer w.mu.RUnlock()
	return w.label
}

type windowSnapshot struct {
	label        apitypes.Label
	layerIDs     map[layout.LayerID]apitypes.LayerID
	splitIDs     map[layout.SplitID]apitypes.SplitID
	lastFocused  map[layout.LayerID]apitypes.BlockID
	recentLayers []layout.LayerID
	layout       layout.Layered[apitypes.BlockID]
	focused      layout.PaneRef
	tiledZoom    apitypes.BlockID
	floatingZoom apitypes.BlockID
}

func (w *Window) snapshot() windowSnapshot {
	w.mu.RLock()
	defer w.mu.RUnlock()
	return w.snapshotLocked()
}

func (w *Window) snapshotLocked() windowSnapshot {
	return windowSnapshot{
		label: w.label, layerIDs: maps.Clone(w.layerIDs), splitIDs: maps.Clone(w.splitIDs),
		lastFocused: maps.Clone(w.lastFocused), recentLayers: slices.Clone(w.recentLayers),
		layout: w.layout.Clone(), focused: w.focused, tiledZoom: w.tiledZoom, floatingZoom: w.floatingZoom,
	}
}

func (w *Window) restoreSnapshotLocked(snapshot windowSnapshot) {
	w.label = snapshot.label
	w.layerIDs = maps.Clone(snapshot.layerIDs)
	w.splitIDs = maps.Clone(snapshot.splitIDs)
	w.lastFocused = maps.Clone(snapshot.lastFocused)
	w.recentLayers = slices.Clone(snapshot.recentLayers)
	w.layout = snapshot.layout.Clone()
	w.focused = snapshot.focused
	// ? The original changes the state inline; the clean layout keeps its layers private.
	if w.focused.LayerID != 0 {
		w.layout.RevealFocusedLayer(w.focused)
	}
	w.tiledZoom, w.floatingZoom = snapshot.tiledZoom, snapshot.floatingZoom
}
