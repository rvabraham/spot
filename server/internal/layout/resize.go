package layout

func (t *Tiled[T]) ResizeSplit(h Handle, ratio float64) bool {
	node, _ := t.liveNode(h)
	s, ok := node.(Split)
	if !ok || !validSplit(s.Direction, ratio) {
		return false
	}
	s.Ratio = ratio
	t.nodes[h] = s
	return true
}

// ? Uses the separating ancestor of the two leaves as the divider.
func (t *Tiled[T]) ResizeSplitBetween(first, second Handle, ratio float64) bool {
	h, ok := t.SplitBetween(first, second)
	return ok && t.ResizeSplit(h, ratio)
}
