package layout

import (
	"encoding/json"
	"fmt"
	"iter"
)

func validSplit(direction SplitDirection, ratio float64) bool {
	return (direction == Horizontal || direction == Vertical) && ratio > 0 && ratio < 1
}

func (d SplitDirection) MarshalJSON() ([]byte, error) { return json.Marshal(d.String()) }

func (d *SplitDirection) UnmarshalJSON(data []byte) error {
	var text string
	if err := json.Unmarshal(data, &text); err != nil {
		return err
	}
	switch text {
	case "horizontal":
		*d = Horizontal
	case "vertical":
		*d = Vertical
	default:
		return fmt.Errorf("invalid split direction %q", text)
	}
	return nil
}

func (t *Tiled[T]) Splits() iter.Seq2[Handle, Split] { return t.SplitsFrom(0) }

func (t *Tiled[T]) SplitsFrom(h Handle) iter.Seq2[Handle, Split] {
	return func(yield func(Handle, Split) bool) { t.yieldSplits(h, yield) }
}

func (t *Tiled[T]) yieldSplits(h Handle, yield func(Handle, Split) bool) bool {
	node, _ := t.liveNode(h)
	split, ok := node.(Split)
	return !ok || yield(h, split) && t.yieldSplits(split.Left, yield) && t.yieldSplits(split.Right, yield)
}

func (t *Tiled[T]) SplitHandle(id SplitID) (Handle, bool) { return t.splitHandleFrom(0, id) }

func (t *Tiled[T]) splitHandleFrom(root Handle, id SplitID) (Handle, bool) {
	for h, s := range t.SplitsFrom(root) {
		if s.ID == id {
			return h, true
		}
	}
	return 0, false
}

func (t *Tiled[T]) SplitRatio(id SplitID) (float64, bool) {
	h, ok := t.SplitHandle(id)
	if !ok {
		return 0, false
	}
	return t.nodes[h].(Split).Ratio, true
}

func (t *Tiled[T]) SetSplitRatio(id SplitID, ratio float64) bool {
	h, ok := t.SplitHandle(id)
	return ok && t.ResizeSplit(h, ratio)
}

func (t *Tiled[T]) SplitBetween(first, second Handle) (Handle, bool) {
	return t.splitBetweenFrom(0, first, second)
}

func (t *Tiled[T]) splitBetweenFrom(root, first, second Handle) (Handle, bool) {
	if first == second {
		return 0, false
	}
	if _, ok := t.Leaf(first); !ok {
		return 0, false
	}
	if _, ok := t.Leaf(second); !ok {
		return 0, false
	}
	ancestors := make(map[Handle]bool)
	for p, ok := t.Parent(first); ok; p, ok = t.Parent(p) {
		ancestors[p] = true
		if p == root {
			break
		}
	}
	if !ancestors[root] {
		return 0, false
	}
	for p, ok := t.Parent(second); ok; p, ok = t.Parent(p) {
		if ancestors[p] {
			return p, true
		}
	}
	return 0, false
}
