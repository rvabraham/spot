package sessionapi

import (
	"slices"
	"strings"

	"github.com/rvabraham/spot/server/internal/session"
	"github.com/rvabraham/spot/server/sdk/apitypes"
)

type BlockView struct {
	ID           apitypes.BlockID            `json:"block_id"`
	Label        apitypes.Label              `json:"label"`
	Creator      string                      `json:"creator_name,omitempty"`
	Flavor       string                      `json:"flavor,omitempty"`
	HostID       string                      `json:"host_id,omitempty"`
	Host         string                      `json:"host,omitempty"`
	Owner        string                      `json:"owner,omitempty"`
	Placement    string                      `json:"placement,omitempty"`
	WindowID     apitypes.WindowID           `json:"window_id,omitzero"`
	LayerID      apitypes.LayerID            `json:"layer_id,omitzero"`
	UI           []string                    `json:"ui,omitempty"`
	Drag         bool                        `json:"drag,omitempty"`
	Drop         []string                    `json:"drop,omitempty"`
	Availability *apitypes.BlockAvailability `json:"availability,omitempty"`
}

type ViewBounds [4]float64

type nodeView struct {
	Rect    ViewBounds       `json:"rect"`
	BlockID apitypes.BlockID `json:"block_id,omitzero"`
	Split   *splitView       `json:"split,omitempty"`
}

type splitView struct {
	ID        apitypes.SplitID `json:"split_id"`
	Direction string           `json:"direction"`
	Ratio     float64          `json:"ratio"`
	Before    *nodeView        `json:"before"`
	After     *nodeView        `json:"after"`
}

type layerView struct {
	ID     apitypes.LayerID    `json:"layer_id"`
	Kind   string              `json:"kind"`
	Bounds ViewBounds          `json:"bounds"`
	State  apitypes.LayerState `json:"state,omitempty"`
	Layout *nodeView           `json:"layout"`
	Blocks []BlockView         `json:"blocks"`
}

type windowView struct {
	ID          apitypes.WindowID `json:"window_id"`
	Label       apitypes.Label    `json:"label,omitempty"`
	Focused     apitypes.BlockID  `json:"focused_block_id,omitzero"`
	Zoomed      apitypes.BlockID  `json:"zoomed_block_id,omitzero"`
	TiledZoomed apitypes.BlockID  `json:"tiled_zoomed_block_id,omitzero"`
	Layers      []layerView       `json:"layers"`
}

type ViewResult struct {
	Revision uint64             `json:"revision"`
	ID       apitypes.SessionID `json:"session_id"`
	Label    apitypes.Label     `json:"label"`
	Active   apitypes.WindowID  `json:"active_window_id,omitzero"`
	Windows  []windowView       `json:"windows,omitempty"`
}

type BlockPresentation func(*BlockView)

func View(r session.Record, presentation ...BlockPresentation) ViewResult {
	out := ViewResult{Revision: r.ViewRevision, ID: r.SessionID, Label: r.Label, Active: r.ActiveWindowID}
	blocks := make(map[apitypes.BlockID]BlockView, len(r.Blocks))
	for _, b := range r.Blocks {
		item := BlockView{ID: b.BlockID, Label: b.Label, Creator: b.CreatorName, Flavor: b.Flavor, HostID: b.HostID, Host: b.Host, Owner: b.Owner, Availability: b.Availability}
		for _, present := range presentation {
			present(&item)
		}
		blocks[b.BlockID] = item
	}
	for _, w := range r.Windows {
		view := windowView{ID: w.WindowID, Label: w.Label, Focused: w.FocusedBlockID, TiledZoomed: w.TiledZoomedBlockID}
		if w.Zoomed {
			view.Zoomed = w.FocusedBlockID
		}
		for _, l := range slices.Concat([]session.LayerRecord{w.Tiled}, w.Floating) {
			layer := layerView{ID: l.LayerID, Kind: "tiled", Bounds: ViewBounds{0, 0, 1, 1}, State: l.State, Blocks: []BlockView{}}
			if l.Rect != nil {
				layer.Kind = "floating"
				layer.Bounds = ViewBounds{l.Rect.X, l.Rect.Y, l.Rect.W, l.Rect.H}
			}
			layer.Layout = projectNode(l.Root, layer.Bounds, func(id apitypes.BlockID) {
				if b, ok := blocks[id]; ok {
					layer.Blocks = append(layer.Blocks, b)
				}
			})
			view.Layers = append(view.Layers, layer)
		}
		out.Windows = append(out.Windows, view)
	}
	return out
}

func projectNode(n *session.NodeRecord, bounds ViewBounds, visit func(apitypes.BlockID)) *nodeView {
	if n == nil {
		return nil
	}
	view := &nodeView{Rect: bounds, BlockID: n.BlockID}
	if s := n.Split; s != nil {
		axis := 0
		if s.Direction == "vertical" {
			axis = 1
		}
		a, b := bounds, bounds
		a[axis+2] *= s.Ratio
		b[axis] += a[axis+2]
		b[axis+2] -= a[axis+2]
		view.Split = &splitView{s.SplitID, s.Direction, s.Ratio, projectNode(s.Before, a, visit), projectNode(s.After, b, visit)}
	} else {
		visit(n.BlockID)
	}
	return view
}

func ListBlocks(r session.Record, presentation ...BlockPresentation) []BlockView {
	type placement struct {
		window apitypes.WindowID
		layer  apitypes.LayerID
	}
	placed := make(map[apitypes.BlockID]placement)
	for _, w := range View(r).Windows {
		for _, l := range w.Layers {
			for _, b := range l.Blocks {
				placed[b.ID] = placement{w.ID, l.ID}
			}
		}
	}
	out := make([]BlockView, 0, len(r.Blocks))
	for _, b := range r.Blocks {
		at := placed[b.BlockID]
		item := BlockView{ID: b.BlockID, Label: b.Label, Creator: b.CreatorName, Flavor: b.Flavor, HostID: b.HostID, Host: b.Host, Owner: b.Owner, WindowID: at.window, Placement: "detached"}
		if !item.WindowID.IsZero() {
			item.Placement = "placed"
		}
		if len(presentation) != 0 {
			item.LayerID = at.layer
		}
		for _, present := range presentation {
			present(&item)
		}
		out = append(out, item)
	}
	slices.SortFunc(out, func(a, b BlockView) int { return strings.Compare(a.ID.String(), b.ID.String()) })
	return out
}
