package sessionapi

import (
	"math"
	"testing"

	"github.com/rvabraham/spot/server/internal/layout"
	"github.com/rvabraham/spot/server/internal/session"
	"github.com/rvabraham/spot/server/sdk/apitypes"
)

func TestDirectionValidation(t *testing.T) {
	s, err := session.New()
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if _, err := FocusDirection(s, "diagonal", false); err == nil {
		t.Fatal("accepted invalid focus direction")
	}
	if _, err := ResizePane(s, apitypes.BlockID{}, apitypes.BlockID{}, "diagonal", 0.5); err == nil {
		t.Fatal("accepted invalid resize direction")
	}
	if _, err := FocusDirection(s, "left", false); err != nil {
		t.Fatal(err)
	}
}

func TestPlacementValidation(t *testing.T) {
	dir, side, ratio, err := Split("vertical", "after", 0)
	if err != nil || dir != layout.Vertical || side != layout.After || ratio != .5 {
		t.Fatalf("default split: %v %v %v %v", dir, side, ratio, err)
	}
	for _, ratio := range []float64{-1, 1, math.NaN()} {
		if _, _, _, err := Split("horizontal", "before", ratio); err == nil {
			t.Errorf("accepted split ratio %v", ratio)
		}
	}
	if _, err := Bounds([]float64{0, 0, 0, 1}); err == nil {
		t.Fatal("accepted a zero-width layer")
	}
	if err := (ResizePaneInput{apitypes.NewBlockID(), apitypes.NewBlockID(), "horizontal", 0}).Validate(); err == nil {
		t.Fatal("accepted an omitted resize ratio")
	}
}

func TestCreationValidation(t *testing.T) {
	leaf := &LayoutSpec{Block: &BlockSpec{Flavor: "terminal.shell"}}
	if err := (WindowSpec{Layout: leaf}).Validate(); err != nil {
		t.Fatal(err)
	}
	if err := (NewSplitInput{Anchor: SplitPlacementAnchor{block: apitypes.NewBlockID()}, WindowID: apitypes.NewWindowID(), Layout: leaf}).Validate(); err == nil {
		t.Fatal("accepted both a block anchor and a window")
	}
	if err := (NewLayerInput{Bounds: []float64{0, 0, 1, 1}}).Validate(); err == nil {
		t.Fatal("accepted a layer without a layout")
	}
	if err := (WindowSpec{Layout: &LayoutSpec{}}).Validate(); err == nil {
		t.Fatal("accepted an empty layout node")
	}
}
