package layout

import (
	"fmt"
	"iter"
	"slices"
)

type Handle uint16
type SplitID uint64
type SplitDirection uint8

const (
	Horizontal SplitDirection = iota
	Vertical
)

func (direction SplitDirection) String() string {
	switch direction {
	case Horizontal:
		return "horizontal"
	case Vertical:
		return "vertical"
	default:
		return fmt.Sprintf("SplitDirection(%d)", uint8(direction))
	}
}

type Node[T any] interface {
	node()
}

type Leaf[T any] struct {
	Value T
}

func (Leaf[T]) node() {}

type splitChildren struct {
	Left      Handle
	Right     Handle
	Direction SplitDirection
}

type Split struct {
	ID    SplitID
	Ratio float64
	splitChildren
}

func (Split) node() {}

type Tiled[T any] struct {
	nodes []Node[T]
	dead  int
}

// ? The clean tree adapter uses immutable branches at the package boundary.
type Tree[T any] struct {
	Value T
	Split *TreeSplit[T]
}

type TreeSplit[T any] struct {
	ID            SplitID
	Direction     SplitDirection
	Ratio         float64
	Before, After *Tree[T]
}

func (t Tiled[T]) Tree() *Tree[T] {
	if len(t.nodes) == 0 {
		return nil
	}
	var visit func(Handle) *Tree[T]
	visit = func(h Handle) *Tree[T] {
		switch n := t.nodes[h].(type) {
		case Leaf[T]:
			return &Tree[T]{Value: n.Value}
		case Split:
			return &Tree[T]{Split: &TreeSplit[T]{ID: n.ID, Direction: n.Direction, Ratio: n.Ratio, Before: visit(n.Left), After: visit(n.Right)}}
		}
		return nil
	}
	return visit(0)
}

func (t *Tiled[T]) liveNode(handle Handle) (Node[T], bool) {
	if !t.validHandle(handle) || t.nodes[handle] == nil {
		return nil, false
	}
	return t.nodes[handle], true
}

func (t *Tiled[T]) validHandle(handle Handle) bool { return int(handle) < len(t.nodes) }

// ? Fixtures store nodes in a flat array without native live-node slots.
func (t *Tiled[T]) liveNodeFrom(root, handle Handle) (Node[T], bool) {
	if root != 0 && !slices.Contains(t.subtreeNodes(root), handle) {
		return nil, false
	}
	return t.liveNode(handle)
}

func (t *Tiled[T]) subtreeNodes(root Handle) []Handle {
	var nodes []Handle
	var walk func(Handle)
	walk = func(h Handle) {
		node, ok := t.liveNode(h)
		if !ok {
			return
		}
		nodes = append(nodes, h)
		if split, ok := node.(Split); ok {
			walk(split.Left)
			walk(split.Right)
		}
	}
	walk(root)
	slices.Sort(nodes)
	return nodes
}

func (t *Tiled[T]) Leaf(handle Handle) (T, bool) {
	node, _ := t.liveNode(handle)
	if leaf, ok := node.(Leaf[T]); ok {
		return leaf.Value, true
	}
	var zero T
	return zero, false
}

func (t *Tiled[T]) SetLeafValue(handle Handle, value T) bool {
	if _, ok := t.Leaf(handle); !ok {
		return false
	}
	t.nodes[handle] = Leaf[T]{Value: value}
	return true
}

func (t *Tiled[T]) SetTree(tree *Tree[T]) bool {
	var nodes []Node[T]
	var appendTree func(*Tree[T]) bool
	appendTree = func(tree *Tree[T]) bool {
		if tree == nil || len(nodes) > int(^Handle(0)) {
			return false
		}
		i := len(nodes)
		nodes = append(nodes, nil)
		if tree.Split == nil {
			nodes[i] = Leaf[T]{Value: tree.Value}
			return true
		}
		left := Handle(len(nodes))
		if !appendTree(tree.Split.Before) {
			return false
		}
		right := Handle(len(nodes))
		if !appendTree(tree.Split.After) {
			return false
		}
		nodes[i] = Split{ID: tree.Split.ID, Ratio: tree.Split.Ratio, splitChildren: splitChildren{Left: left, Right: right, Direction: tree.Split.Direction}}
		return true
	}
	if tree != nil && !appendTree(tree) {
		return false
	}
	t.nodes, t.dead = nodes, 0
	return true
}

func (t *Tiled[T]) Count() int {
	if len(t.nodes) == 0 {
		return 0
	}
	return t.countLeaves(0)
}

func (t *Tiled[T]) IsEmpty() bool { return len(t.nodes) == 0 }

func (t *Tiled[T]) IsSplit() bool {
	n, _ := t.liveNode(0)
	_, ok := n.(Split)
	return ok
}

func (t *Tiled[T]) Get(h Handle) (Node[T], bool) { return t.liveNode(h) }

// ? SplitAt keeps the replaced handle as the split, allocating two new leaves.
func (t *Tiled[T]) SplitAt(h Handle, id SplitID, direction SplitDirection, side Side, ratio float64, value T) (Handle, bool) {
	if !validSplit(direction, ratio) || side != Before && side != After {
		return 0, false
	}
	if t.IsEmpty() && h == 0 {
		t.nodes = append(t.nodes, Leaf[T]{Value: value})
		return 0, true
	}
	leaf, ok := t.liveNode(h)
	if _, isLeaf := leaf.(Leaf[T]); !ok || !isLeaf || len(t.nodes) > int(^Handle(0))-1 {
		return 0, false
	}
	if _, exists := t.SplitHandle(id); exists {
		return 0, false
	}
	fresh, old := Handle(len(t.nodes)), Handle(len(t.nodes)+1)
	t.nodes = append(t.nodes, Leaf[T]{Value: value}, leaf)
	if side == Before {
		t.nodes[h] = Split{ID: id, Ratio: ratio, splitChildren: splitChildren{fresh, old, direction}}
	} else {
		t.nodes[h] = Split{ID: id, Ratio: ratio, splitChildren: splitChildren{old, fresh, direction}}
	}
	return fresh, true
}

func (t *Tiled[T]) Parent(h Handle) (Handle, bool) {
	if _, ok := t.liveNode(h); !ok || h == 0 {
		return 0, false
	}
	return t.findParent(0, h)
}

func (t *Tiled[T]) findParent(root, h Handle) (Handle, bool) {
	if s, ok := t.nodes[root].(Split); ok {
		if s.Left == h || s.Right == h {
			return root, true
		}
		if parent, found := t.findParent(s.Left, h); found {
			return parent, true
		}
		return t.findParent(s.Right, h)
	}
	return 0, false
}

// ? Removal collapses the sibling into the parent slot; other live handles are maintained.
func (t *Tiled[T]) Remove(h Handle) (T, bool) {
	value, ok := t.Leaf(h)
	if !ok {
		return value, false
	}
	if h == 0 {
		t.nodes = nil
		t.dead = 0
		return value, true
	}
	parent, ok := t.Parent(h)
	if !ok {
		return value, false
	}
	split := t.nodes[parent].(Split)
	sibling := split.Left
	if sibling == h {
		sibling = split.Right
	}
	t.nodes[parent] = t.nodes[sibling]
	t.nodes[sibling], t.nodes[h] = nil, nil
	t.dead += 2
	for len(t.nodes) > 0 && t.nodes[len(t.nodes)-1] == nil {
		t.nodes = t.nodes[:len(t.nodes)-1]
		t.dead--
	}
	return value, true
}

func (t *Tiled[T]) All() iter.Seq2[Handle, T] { return t.From(0) }

func (t *Tiled[T]) From(h Handle) iter.Seq2[Handle, T] {
	return func(yield func(Handle, T) bool) {
		if _, ok := t.liveNodeFrom(0, h); ok {
			t.yieldLeaves(h, yield)
		}
	}
}

func (t *Tiled[T]) yieldLeaves(h Handle, yield func(Handle, T) bool) bool {
	node, _ := t.liveNode(h)
	switch n := node.(type) {
	case Leaf[T]:
		return yield(h, n.Value)
	case Split:
		return t.yieldLeaves(n.Left, yield) && t.yieldLeaves(n.Right, yield)
	default:
		return true
	}
}

func (t *Tiled[T]) Values() iter.Seq[T] {
	return func(yield func(T) bool) {
		for _, value := range t.All() {
			if !yield(value) {
				break
			}
		}
	}
}

func (t *Tiled[T]) countLeaves(handle Handle) int {
	switch node := t.nodes[handle].(type) {
	case Leaf[T]:
		return 1
	case Split:
		return t.countLeaves(node.Left) + t.countLeaves(node.Right)
	default:
		return 0
	}
}
