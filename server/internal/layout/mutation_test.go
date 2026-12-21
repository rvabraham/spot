package layout

import (
	"encoding/json"
	"slices"
	"testing"
)

func TestDirectionAndSideJSON(t *testing.T) {
	value := struct {
		Direction Direction `json:"direction"`
		Side      Side      `json:"side"`
	}{Down, After}
	data, err := json.Marshal(value)
	if err != nil || string(data) != `{"direction":"down","side":"after"}` {
		t.Fatalf("marshal: %s, %v", data, err)
	}
	decoded := value
	decoded.Direction, decoded.Side = Left, Before
	if err := json.Unmarshal(data, &decoded); err != nil || decoded != value {
		t.Fatalf("unmarshal: %+v, %v", decoded, err)
	}
	if err := json.Unmarshal([]byte(`"unknown"`), &decoded.Direction); err == nil || decoded.Direction != Down {
		t.Fatalf("invalid direction: %v, %v", decoded.Direction, err)
	}
}

func TestLayerViews(t *testing.T) {
	var layers Layered[string]
	floating, ok := layers.AddFloating(FloatingRect{W: 0.5, H: 0.5}, "floating")
	if !ok {
		t.Fatal("floating layer rejected")
	}
	view, ok := layers.Layer(floating.LayerID)
	if !ok || view.Root.Value != "floating" {
		t.Fatalf("floating layer: %+v, %v", view, ok)
	}
	count := 0
	for layer := range layers.Layers() {
		count++
		if layer.ID != 0 {
			t.Fatalf("first layer: %v", layer.ID)
		}
		break
	}
	if count != 1 {
		t.Fatalf("layer count: %v", count)
	}
}

func TestTiledTreeOrder(t *testing.T) {
	var tiled Tiled[string]
	if !tiled.SetTree(&Tree[string]{Split: &TreeSplit[string]{ID: 1, Direction: Horizontal, Ratio: .5,
		Before: &Tree[string]{Value: "a"},
		After:  &Tree[string]{Split: &TreeSplit[string]{ID: 2, Direction: Vertical, Ratio: .5, Before: &Tree[string]{Value: "b"}, After: &Tree[string]{Value: "c"}}},
	}}) {
		t.Fatal("tree rejected")
	}
	first, ok := tiled.Deepest(0, Before)
	if !ok {
		t.Fatal("no first leaf")
	}
	second, ok := tiled.Next(first)
	if v, _ := tiled.Leaf(second); !ok || v != "b" {
		t.Fatal(v)
	}
	last, ok := tiled.Deepest(0, After)
	if v, _ := tiled.Leaf(last); !ok || v != "c" {
		t.Fatal(v)
	}
	if prev, ok := tiled.Previous(last); !ok || prev != second {
		t.Fatal(prev, ok)
	}
	if _, ok := tiled.Next(last); ok {
		t.Fatal("wrapped at end")
	}
}

func TestTiledSplitResizeCollapse(t *testing.T) {
	var layout Tiled[string]
	root, _ := layout.SplitAt(0, 0, Horizontal, After, .5, "first")
	second, ok := layout.SplitAt(root, 12, Vertical, After, .5, "second")
	if !ok || layout.Count() != 2 {
		t.Fatal("split failed")
	}
	var first Handle
	for h, v := range layout.All() {
		if v == "first" {
			first = h
		}
	}
	if !layout.ResizeSplitBetween(first, second, .25) {
		t.Fatal("resize failed")
	}
	if ratio, _ := layout.SplitRatio(12); ratio != .25 {
		t.Fatalf("ratio = %f", ratio)
	}
	if value, ok := layout.Remove(second); !ok || value != "second" {
		t.Fatal("remove failed")
	}
	if v, ok := layout.Leaf(0); !ok || v != "first" || layout.Count() != 1 {
		t.Fatalf("collapse: %q %v", v, ok)
	}
}

func TestFloatingLayerMoves(t *testing.T) {
	var layout Layered[string]
	rect := FloatingRect{X: .1, Y: .1, W: .5, H: .5}
	a, ok := layout.AddFloating(rect, "first")
	if !ok {
		t.Fatal("float failed")
	}
	b, ok := layout.AddFloating(rect, "second")
	if !ok || !layout.MoveBelow(b.LayerID, a.LayerID) {
		t.Fatal("reorder failed")
	}
	if got := slices.Collect(layout.Values()); !slices.Equal(got, []string{"second", "first"}) {
		t.Fatal(got)
	}
	if !layout.SetFloatingState(b.LayerID, LayerMinimized) {
		t.Fatal("minimize failed")
	}
	if _, ok := layout.Tile(b, 0, 1, Horizontal, Before, .5); !ok {
		t.Fatal("tile failed")
	}
	if got := slices.Collect(layout.Values()); !slices.Equal(got, []string{"second", "first"}) {
		t.Fatal(got)
	}
	if _, ok := layout.AddFloating(FloatingRect{W: 2, H: 1}, "bad"); ok {
		t.Fatal("out-of-bounds rectangle accepted")
	}
}
