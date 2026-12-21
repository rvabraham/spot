package layout

import "testing"

func TestSpatialAndGoto(t *testing.T) {
	var tiled Tiled[string]
	leaf := func(value string) *Tree[string] { return &Tree[string]{Value: value} }
	tiled.SetTree(&Tree[string]{Split: &TreeSplit[string]{Direction: Horizontal, Ratio: .4, Before: leaf("left"), After: &Tree[string]{Split: &TreeSplit[string]{Direction: Vertical, Ratio: .5, Before: leaf("top right"), After: leaf("bottom right")}},
	}})
	rects := tiled.Spatial(Rect{Width: 100, Height: 20})
	if rects[4] != (Rect{X: 40, Y: 10, Width: 60, Height: 10}) {
		t.Fatalf("bottom right = %+v", rects[4])
	}
	if next, ok := tiled.Goto(3, Down); !ok || next != 4 {
		t.Fatalf("down = %v,%v", next, ok)
	}
	if next, ok := tiled.Goto(4, Left); !ok || next != 1 {
		t.Fatalf("left = %v,%v", next, ok)
	}
	if _, ok := tiled.Goto(1, Left); ok {
		t.Fatal("left edge has another pane")
	}
}
