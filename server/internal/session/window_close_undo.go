package session

import (
	"context"

	"github.com/rvabraham/spot/server/sdk/apitypes"
)

// ? Undo retains persistable records rather than native live block handles.
type closedTab struct{ closedPlacement }

func newClosedTab(window *Window, index int) *closedTab {
	return &closedTab{closedPlacement{window: window.record(), index: index}}
}

func (s *Session) holdClosedTab(w *Window, index int) (*closedTab, []*Block) {
	tab := newClosedTab(w, index)
	var blocks []*Block
	held := make(map[apitypes.BlockID]bool)
	for _, ref := range w.layout.Panes() {
		id, _ := w.layout.Resolve(ref)
		if b := s.blocks[id]; b != nil {
			held[id] = true
			tab.blocks = append(tab.blocks, b.recordLocked())
			blocks = append(blocks, b)
		}
	}
	tab.dropPanesNotHeld(held)
	return tab, blocks
}

func (tab *closedTab) dropPanesNotHeld(held map[apitypes.BlockID]bool) {
	keep := func(id apitypes.BlockID) bool { return held[id] }
	tab.window.Tiled.Root = tab.window.Tiled.Root.prune(keep)
	for i := range tab.window.Floating {
		layer := &tab.window.Floating[i]
		layer.Root = layer.Root.prune(keep)
	}
}

// ? Reopen saved records instead of releasing native held blocks into their original placement.
func (s *Session) undoCloseWindow(ctx context.Context, entry closedPlacement) (*Window, error) {
	return s.reopenBlocks(ctx, entry)
}
