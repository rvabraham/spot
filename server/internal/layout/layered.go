package layout

import (
	"iter"
	"slices"
)

type LayerID uint16
type LayerState uint8

const (
	LayerNormal LayerState = iota
	LayerMinimized
)

type FloatingRect struct {
	X, Y, W, H float64
}

func (r FloatingRect) Valid() bool {
	return r.X >= 0 && r.Y >= 0 && r.W > 0 && r.H > 0 && r.X+r.W <= 1 && r.Y+r.H <= 1
}

type layeredLayer[T any] struct {
	id    LayerID
	rect  FloatingRect
	tiled Tiled[T]
	state LayerState
}

type Layered[T any] struct {
	tiled           layeredLayer[T]
	floating        []*layeredLayer[T]
	nextLayerID     LayerID
	layerIDsWrapped bool
}

type PaneRef struct {
	LayerID LayerID
	Handle  Handle
}

// ? LayerTree is a clean adapter for session mutations and records.
type LayerTree[T any] struct {
	ID    LayerID
	Rect  FloatingRect
	State LayerState
	Root  *Tree[T]
}

func (l *Layered[T]) Trees() []LayerTree[T] {
	var result []LayerTree[T]
	for layer := range l.Layers() {
		result = append(result, layer)
	}
	return result
}

// ? The fixture exposes tree snapshots instead of native layer views.
func (l *layeredLayer[T]) view() LayerTree[T] {
	return LayerTree[T]{ID: l.id, Rect: l.rect, State: l.state, Root: l.tiled.Tree()}
}

func (l *Layered[T]) Layer(id LayerID) (LayerTree[T], bool) {
	layer := l.layerAt(id)
	if layer == nil {
		return LayerTree[T]{}, false
	}
	return layer.view(), true
}

func (l *Layered[T]) Layers() iter.Seq[LayerTree[T]] {
	return func(yield func(LayerTree[T]) bool) {
		if !yield(l.tiled.view()) {
			return
		}
		for _, layer := range l.floating {
			if !yield(layer.view()) {
				return
			}
		}
	}
}

func (l *Layered[T]) SetTrees(trees []LayerTree[T]) bool {
	var next Layered[T]
	seen := make(map[LayerID]bool)
	for _, tree := range trees {
		if seen[tree.ID] {
			return false
		}
		seen[tree.ID] = true
		layer := layeredLayer[T]{id: tree.ID, rect: tree.Rect, state: tree.State}
		if !layer.tiled.SetTree(tree.Root) {
			return false
		}
		if tree.ID == 0 {
			next.tiled = layer
		} else {
			next.floating = append(next.floating, &layer)
		}
	}
	*l = next
	return true
}

func (l *Layered[T]) Resolve(ref PaneRef) (T, bool) {
	if t := l.tiledAt(ref.LayerID); t != nil {
		return t.Leaf(ref.Handle)
	}
	var zero T
	return zero, false
}

func (l *Layered[T]) tiledAt(id LayerID) *Tiled[T] {
	if layer := l.layerAt(id); layer != nil {
		return &layer.tiled
	}
	return nil
}

func (l *Layered[T]) layerAt(id LayerID) *layeredLayer[T] {
	if id == 0 {
		return &l.tiled
	}
	for _, layer := range l.floating {
		if layer.id == id {
			return layer
		}
	}
	return nil
}

func (l *Layered[T]) Goto(from PaneRef, direction Direction) (PaneRef, bool) {
	return l.nearestPane(from, direction)
}

// ? Search only the source layer, like the existing fixture.
func (l *Layered[T]) nearestPane(from PaneRef, direction Direction) (PaneRef, bool) {
	if layer := l.layerAt(from.LayerID); layer != nil {
		return layer.nearestPaneIn(from.Handle, direction)
	}
	return PaneRef{}, false
}

func (l *layeredLayer[T]) nearestPaneIn(from Handle, direction Direction) (PaneRef, bool) {
	handle, ok := l.tiled.Goto(from, direction)
	return PaneRef{LayerID: l.id, Handle: handle}, ok
}

func (l *Layered[T]) WrapDirection(from PaneRef, direction Direction) (PaneRef, bool) {
	t := l.tiledAt(from.LayerID)
	if t == nil {
		return PaneRef{}, false
	}
	h, ok := t.wrapDirection(from.Handle, direction)
	return PaneRef{LayerID: from.LayerID, Handle: h}, ok
}

func (l *Layered[T]) Panes() []PaneRef {
	var refs []PaneRef
	for ref := range l.All() {
		refs = append(refs, ref)
	}
	return refs
}

func (l *Layered[T]) IsEmpty() bool { return l.tiled.tiled.IsEmpty() && len(l.floating) == 0 }

func (l *Layered[T]) All() iter.Seq2[PaneRef, T] {
	return func(yield func(PaneRef, T) bool) {
		if !l.tiled.yieldPanes(yield) {
			return
		}
		for _, layer := range l.floating {
			if !layer.yieldPanes(yield) {
				return
			}
		}
	}
}

func (l *layeredLayer[T]) yieldPanes(yield func(PaneRef, T) bool) bool {
	return l.yieldPanesFrom(0, yield)
}

func (l *layeredLayer[T]) yieldPanesFrom(root Handle, yield func(PaneRef, T) bool) bool {
	return l.tiled.yieldLeaves(root, func(h Handle, value T) bool { return yield(PaneRef{l.id, h}, value) })
}

func (l *layeredLayer[T]) yieldValues(yield func(T) bool) bool {
	return l.yieldValuesFrom(0, yield)
}

func (l *layeredLayer[T]) yieldValuesFrom(root Handle, yield func(T) bool) bool {
	return l.tiled.yieldLeaves(root, func(_ Handle, value T) bool { return yield(value) })
}

func (l *Layered[T]) Values() iter.Seq[T] {
	return func(yield func(T) bool) {
		if !l.tiled.yieldValues(yield) {
			return
		}
		for _, layer := range l.floating {
			if !layer.yieldValues(yield) {
				return
			}
		}
	}
}

func (l *Layered[T]) Get(ref PaneRef) (T, bool) { return l.Resolve(ref) }

func (l *Layered[T]) SetLeafValue(ref PaneRef, value T) bool {
	t := l.tiledAt(ref.LayerID)
	return t != nil && t.SetLeafValue(ref.Handle, value)
}

func (l *Layered[T]) First() (PaneRef, bool) {
	if ref, ok := firstPane(&l.tiled); ok {
		return ref, ok
	}
	for _, layer := range l.floating {
		if ref, ok := firstPane(layer); ok {
			return ref, ok
		}
	}
	return PaneRef{}, false
}

func (l *Layered[T]) Last() (PaneRef, bool) {
	for i := len(l.floating) - 1; i >= 0; i-- {
		if ref, ok := lastPane(l.floating[i]); ok {
			return ref, ok
		}
	}
	return lastPane(&l.tiled)
}

func firstPane[T any](layer *layeredLayer[T]) (PaneRef, bool) {
	handle, ok := layer.tiled.Deepest(0, Before)
	return PaneRef{LayerID: layer.id, Handle: handle}, ok
}

func lastPane[T any](layer *layeredLayer[T]) (PaneRef, bool) {
	handle, ok := layer.tiled.Deepest(0, After)
	return PaneRef{LayerID: layer.id, Handle: handle}, ok
}

func (l *Layered[T]) Next(ref PaneRef, wrap bool) (PaneRef, bool) { return l.next(ref, wrap) }
func (l *Layered[T]) Previous(ref PaneRef, wrap bool) (PaneRef, bool) {
	return l.previous(ref, wrap)
}

func (l *Layered[T]) next(ref PaneRef, wrap bool) (PaneRef, bool) {
	return l.relative(ref, 1, wrap)
}

func (l *Layered[T]) previous(ref PaneRef, wrap bool) (PaneRef, bool) {
	return l.relative(ref, -1, wrap)
}

func (l *Layered[T]) relative(ref PaneRef, step int, wrap bool) (PaneRef, bool) {
	refs := l.Panes()
	i := slices.Index(refs, ref)
	if i < 0 || len(refs) < 2 {
		return PaneRef{}, false
	}
	target := i + step
	if wrap {
		target = (target + len(refs)) % len(refs)
	}
	if target < 0 || target >= len(refs) {
		return PaneRef{}, false
	}
	return refs[target], true
}

func (l *Layered[T]) PreviousOrNext(ref PaneRef) (PaneRef, bool) {
	if previous, ok := l.Previous(ref, false); ok {
		return previous, true
	}
	return l.Next(ref, false)
}

func (l *Layered[T]) allocateLayerID() (LayerID, bool) {
	for range int(^LayerID(0)) {
		l.nextLayerID++
		if l.nextLayerID == 0 {
			l.layerIDsWrapped = true
			l.nextLayerID = 1
		}
		if l.tiledAt(l.nextLayerID) == nil {
			return l.nextLayerID, true
		}
	}
	return 0, false
}

func (l *Layered[T]) AddFloating(rect FloatingRect, value T) (PaneRef, bool) {
	if !rect.Valid() {
		return PaneRef{}, false
	}
	id, ok := l.allocateLayerID()
	if !ok {
		return PaneRef{}, false
	}
	layer := &layeredLayer[T]{id: id, rect: rect}
	layer.tiled.SetTree(&Tree[T]{Value: value})
	l.floating = append(l.floating, layer)
	return PaneRef{LayerID: id}, true
}

func (l *Layered[T]) floatingIndex(id LayerID) int {
	return slices.IndexFunc(l.floating, func(layer *layeredLayer[T]) bool { return layer.id == id })
}

func (l *Layered[T]) RemoveLayer(id LayerID) bool {
	index := l.floatingIndex(id)
	if index < 0 {
		return false
	}
	l.floating = slices.Delete(l.floating, index, index+1)
	return true
}

func (l *Layered[T]) RemoveRef(ref PaneRef) (T, bool) {
	if tiled := l.tiledAt(ref.LayerID); tiled != nil {
		value, ok := tiled.Remove(ref.Handle)
		if ok && tiled.IsEmpty() && ref.LayerID != 0 {
			l.RemoveLayer(ref.LayerID)
		}
		return value, ok
	}
	var zero T
	return zero, false
}

// ? Move a single pane instead of transferring a layer's subtree.
func (l *Layered[T]) Float(ref PaneRef, rect FloatingRect) (PaneRef, bool) {
	value, ok := l.Resolve(ref)
	if !ok {
		return PaneRef{}, false
	}
	fresh, ok := l.AddFloating(rect, value)
	if !ok {
		return PaneRef{}, false
	}
	l.RemoveRef(ref)
	return fresh, true
}

func (l *Layered[T]) Tile(ref PaneRef, target Handle, id SplitID, direction SplitDirection, side Side, ratio float64) (PaneRef, bool) {
	if ref.LayerID == 0 {
		return PaneRef{}, false
	}
	value, ok := l.Resolve(ref)
	if !ok {
		return PaneRef{}, false
	}
	h, ok := l.tiled.tiled.SplitAt(target, id, direction, side, ratio, value)
	if !ok {
		return PaneRef{}, false
	}
	l.RemoveRef(ref)
	return PaneRef{Handle: h}, true
}

func (l *Layered[T]) SetFloatingRect(id LayerID, rect FloatingRect) bool {
	index := l.floatingIndex(id)
	if index < 0 || !rect.Valid() {
		return false
	}
	l.floating[index].rect = rect
	return true
}

func (l *Layered[T]) SetFloatingState(id LayerID, state LayerState) bool {
	index := l.floatingIndex(id)
	if index < 0 || state > LayerMinimized {
		return false
	}
	l.floating[index].state = state
	return true
}

func (l *Layered[T]) Raise(id LayerID) bool { return l.moveTo(id, len(l.floating)-1) }
func (l *Layered[T]) Lower(id LayerID) bool { return l.moveTo(id, 0) }

func (l *Layered[T]) MoveAbove(id, other LayerID) bool { return l.moveRelative(id, other, After) }
func (l *Layered[T]) MoveBelow(id, other LayerID) bool { return l.moveRelative(id, other, Before) }

func (l *Layered[T]) moveRelative(id, other LayerID, side Side) bool {
	source, target := l.floatingIndex(id), l.floatingIndex(other)
	if source < 0 || target < 0 || source == target {
		return false
	}
	if source < target {
		target--
	}
	if side == After {
		target++
	}
	return l.moveTo(id, target)
}

func (l *Layered[T]) moveTo(id LayerID, target int) bool {
	index := l.floatingIndex(id)
	if index < 0 || target < 0 || target >= len(l.floating) || target == index {
		return false
	}
	layer := l.floating[index]
	l.floating = slices.Delete(l.floating, index, index+1)
	l.floating = slices.Insert(l.floating, target, layer)
	return true
}

func (l Layered[T]) Clone() Layered[T] {
	l.tiled.tiled = l.tiled.tiled.Clone()
	if len(l.floating) == 0 {
		l.floating = nil
		return l
	}
	floating := make([]*layeredLayer[T], len(l.floating))
	for i, layer := range l.floating {
		cloned := *layer
		cloned.tiled = cloned.tiled.Clone()
		floating[i] = &cloned
	}
	l.floating = floating
	return l
}

func (l *Layered[T]) RevealFocusedLayer(ref PaneRef) {
	for _, layer := range l.floating {
		if layer.id == ref.LayerID {
			layer.state = 0
			return
		}
	}
}

func (t Tiled[T]) Clone() Tiled[T] {
	t.nodes = slices.Clone(t.nodes)
	return t
}

func (l *Layered[T]) Count() int {
	count := l.tiled.tiled.Count()
	for _, layer := range l.floating {
		count += layer.tiled.Count()
	}
	return count
}
