package layout

import (
	"encoding/json"
	"fmt"
	"math"
)

func (d Direction) MarshalJSON() ([]byte, error) { return json.Marshal(d.String()) }

func (d *Direction) UnmarshalJSON(data []byte) error {
	var name string
	if err := json.Unmarshal(data, &name); err != nil {
		return err
	}
	for value := Left; value <= Down; value++ {
		if value.String() == name {
			*d = value
			return nil
		}
	}
	return fmt.Errorf("invalid direction %q", name)
}

func (s Side) MarshalJSON() ([]byte, error) { return json.Marshal(s.String()) }

func (s *Side) UnmarshalJSON(data []byte) error {
	var name string
	if err := json.Unmarshal(data, &name); err != nil {
		return err
	}
	for value := Before; value <= After; value++ {
		if value.String() == name {
			*s = value
			return nil
		}
	}
	return fmt.Errorf("invalid side %q", name)
}

type Direction int

const (
	Left Direction = iota
	Right
	Up
	Down
)

func (d Direction) String() string {
	switch d {
	case Left:
		return "left"
	case Right:
		return "right"
	case Up:
		return "up"
	case Down:
		return "down"
	default:
		return fmt.Sprintf("Direction(%d)", int(d))
	}
}

type Side int

const (
	Before Side = iota
	After
)

func (side Side) String() string {
	switch side {
	case Before:
		return "before"
	case After:
		return "after"
	default:
		return fmt.Sprintf("Side(%d)", int(side))
	}
}

type Rect struct {
	X, Y, Width, Height float64
}

type Axis uint8

func (t *Tiled[T]) Deepest(handle Handle, side Side) (Handle, bool) {
	if side != Before && side != After {
		return 0, false
	}
	for {
		node, ok := t.liveNode(handle)
		if !ok {
			return 0, false
		}
		split, ok := node.(Split)
		if !ok {
			return handle, true
		}
		if side == Before {
			handle = split.Left
		} else {
			handle = split.Right
		}
	}
}

func (t *Tiled[T]) Previous(handle Handle) (Handle, bool) {
	return t.adjacent(handle, Before)
}

func (t *Tiled[T]) Next(handle Handle) (Handle, bool) {
	return t.adjacent(handle, After)
}

func (t *Tiled[T]) adjacent(handle Handle, side Side) (Handle, bool) {
	if _, ok := t.Leaf(handle); !ok {
		return 0, false
	}
	for {
		parent, ok := t.Parent(handle)
		if !ok {
			return 0, false
		}
		split := t.nodes[parent].(Split)
		if side == Before && handle == split.Right {
			return t.Deepest(split.Left, After)
		}
		if side == After && handle == split.Left {
			return t.Deepest(split.Right, Before)
		}
		handle = parent
	}
}

// ? Axis names describe the coordinate that changes, not recovered enum names.
const (
	AxisX Axis = iota
	AxisY
)

// arm64: 0x1006bd360. The default branch returns the input rectangle twice.
func splitRects(ratio float64, rect Rect, axis Axis) (Rect, Rect) {
	before, after := rect, rect
	switch axis {
	case AxisX:
		before.Width = ratio * rect.Width
		after.X += before.Width
		after.Width = rect.Width * (1 - ratio)
	case AxisY:
		before.Height = ratio * rect.Height
		after.Y += before.Height
		after.Height = rect.Height * (1 - ratio)
	}
	return before, after
}

func (t *Tiled[T]) Spatial(rect Rect) map[Handle]Rect {
	result := make(map[Handle]Rect)
	if len(t.nodes) > 0 {
		t.fillRects(0, rect, result)
	}
	return result
}

func (t *Tiled[T]) fillRects(handle Handle, rect Rect, result map[Handle]Rect) {
	result[handle] = rect
	if node, ok := t.nodes[handle].(Split); ok {
		axis := AxisX
		if node.Direction == Vertical {
			axis = AxisY
		}
		before, after := splitRects(node.Ratio, rect, axis)
		t.fillRects(node.Left, before, result)
		t.fillRects(node.Right, after, result)
	}
}

func rectOriginDistanceSq(a, b Rect) float64 {
	dx, dy := a.X-b.X, a.Y-b.Y
	return dx*dx + dy*dy
}

// ? Rank candidates with overlapping edges before off-axis candidates.
func (t *Tiled[T]) Goto(from Handle, direction Direction) (Handle, bool) {
	rects := t.Spatial(Rect{Width: 1, Height: 1})
	origin, ok := t.rectOf(rects, from)
	if _, leaf := t.Leaf(from); !ok || !leaf {
		return 0, false
	}
	return t.nearestLeaf(from, direction, origin, rects)
}

// ? The fixture indexes rectangles once instead of walking the tree per lookup.
func (t *Tiled[T]) rectOf(rects map[Handle]Rect, handle Handle) (Rect, bool) {
	rect, ok := rects[handle]
	return rect, ok
}

func (t *Tiled[T]) nearestLeaf(from Handle, direction Direction, origin Rect, rects map[Handle]Rect) (Handle, bool) {
	return t.nearestLeafIn(0, from, direction, origin, rects)
}

// ? Retains the fixture's handle-order tie break.
func (t *Tiled[T]) nearestLeafIn(root, from Handle, direction Direction, origin Rect, rects map[Handle]Rect) (Handle, bool) {
	var best Handle
	found, bestOverlap := false, false
	bestDistance := math.Inf(1)
	for _, handle := range t.subtreeNodes(root) {
		if handle == from {
			continue
		}
		if _, leaf := t.Leaf(handle); !leaf {
			continue
		}
		rect := rects[handle]
		overlap, eligible := false, false
		switch direction {
		case Left, Right:
			overlap = origin.Y < rect.Y+rect.Height && rect.Y < origin.Y+origin.Height
			eligible = (direction == Left && rect.X < origin.X) || (direction == Right && rect.X > origin.X)
		case Up, Down:
			overlap = origin.X < rect.X+rect.Width && rect.X < origin.X+origin.Width
			eligible = (direction == Up && rect.Y < origin.Y) || (direction == Down && rect.Y > origin.Y)
		}
		distance := rectOriginDistanceSq(origin, rect)
		if eligible && (!found || overlap && !bestOverlap || overlap == bestOverlap && distance < bestDistance) {
			best, found, bestOverlap, bestDistance = handle, true, overlap, distance
		}
	}
	return best, found
}

// ? On a wrap, choose the opposite edge and prefer a pane in the same row or column.
func (t *Tiled[T]) wrapDirection(from Handle, direction Direction) (Handle, bool) {
	rects := t.Spatial(Rect{Width: 1, Height: 1})
	origin, ok := rects[from]
	if !ok {
		return 0, false
	}
	bestEdge, bestDistance := math.Inf(1), math.Inf(1)
	var best Handle
	for i := range t.nodes {
		h := Handle(i)
		if _, ok := t.Leaf(h); !ok || h == from {
			continue
		}
		r := rects[h]
		var edge, distance float64
		switch direction {
		case Left:
			edge = 1 - r.X - r.Width
			distance = math.Max(0, math.Max(origin.Y-r.Y-r.Height, r.Y-origin.Y-origin.Height))
		case Right:
			edge = r.X
			distance = math.Max(0, math.Max(origin.Y-r.Y-r.Height, r.Y-origin.Y-origin.Height))
		case Up:
			edge = 1 - r.Y - r.Height
			distance = math.Max(0, math.Max(origin.X-r.X-r.Width, r.X-origin.X-origin.Width))
		case Down:
			edge = r.Y
			distance = math.Max(0, math.Max(origin.X-r.X-r.Width, r.X-origin.X-origin.Width))
		default:
			return 0, false
		}
		if edge < bestEdge || edge == bestEdge && distance < bestDistance {
			best, bestEdge, bestDistance = h, edge, distance
		}
	}
	return best, !math.IsInf(bestEdge, 1)
}
