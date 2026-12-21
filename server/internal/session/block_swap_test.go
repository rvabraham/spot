package session

import (
	"context"
	"testing"
)

func TestSwapBlocksAcrossWindows(t *testing.T) {
	ctx := context.Background()
	s, err := New(WithCreator("local", func(context.Context, BlockRecord) (BlockImplementation, error) {
		return closeBlockFunc(func() error { return nil }), nil
	}))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	a, err := s.NewBlock(ctx, "local.Terminal")
	if err != nil {
		t.Fatal(err)
	}
	b, err := s.NewBlock(ctx, "local.Terminal")
	if err != nil {
		t.Fatal(err)
	}
	wa, err := s.NewWindow(a.ID())
	if err != nil {
		t.Fatal(err)
	}
	wb, err := s.NewWindow(b.ID())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.FocusBlock(a.ID()); err != nil {
		t.Fatal(err)
	}
	if _, err := s.ZoomBlock(a.ID(), true); err != nil {
		t.Fatal(err)
	}
	if _, err := s.SwapBlocks(a.ID(), b.ID()); err != nil {
		t.Fatal(err)
	}
	r := s.Record()
	if r.ActiveWindowID != wb.ID() || r.Windows[0].WindowID != wa.ID() || r.Windows[0].Tiled.Root.BlockID != b.ID() || r.Windows[1].Tiled.Root.BlockID != a.ID() || !r.Windows[1].Zoomed {
		t.Fatalf("unexpected placement: %+v", r.Windows)
	}
}
