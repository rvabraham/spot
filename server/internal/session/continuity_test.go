package session

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"testing"
	"time"

	"github.com/rvabraham/spot/server/internal/layout"
	"github.com/rvabraham/spot/server/sdk/apitypes"
)

func TestTiledWindowTransfer(t *testing.T) {
	ctx := context.Background()
	creator := WithCreator("local", func(context.Context, BlockRecord) (BlockImplementation, error) {
		return &continuityBlock{}, nil
	})
	source, err := New(creator)
	if err != nil {
		t.Fatal(err)
	}
	defer source.Close()
	destination, err := New(creator)
	if err != nil {
		t.Fatal(err)
	}
	defer destination.Close()

	pane := func() *LayoutReq { return &LayoutReq{Block: &BlockCreateReq{Flavor: "local.Terminal"}} }
	window, _, err := source.NewBlockTiled(ctx, &LayoutReq{Split: &LayoutSplitReq{
		Direction: layout.Horizontal, Ratio: 0.5, Before: pane(), After: pane(),
	}})
	if err != nil {
		t.Fatal(err)
	}
	blockIDs := make([]apitypes.BlockID, 0, 2)
	for block := range source.Blocks() {
		blockIDs = append(blockIDs, block.ID())
	}
	transfer, err := source.ReleaseWindow(window.ID())
	if err != nil {
		t.Fatal(err)
	}
	if transfer.ID() != window.ID() || !transfer.WasActive() || source.Window(window.ID()) != nil {
		t.Fatal("release did not remove the active window")
	}
	if err := destination.CheckAdoptWindow(transfer); err != nil {
		t.Fatal(err)
	}
	adopted, err := destination.AdoptWindow(ctx, transfer)
	if err != nil {
		t.Fatal(err)
	}
	if adopted.ID() != window.ID() || adopted.PaneCount() != 2 || len(blockIDs) != 2 {
		t.Fatal("adoption did not preserve the tiled placement")
	}
	for _, id := range blockIDs {
		if _, ok := source.Block(id); ok {
			t.Fatal("released block still registered at source")
		}
		if block, ok := destination.Block(id); !ok || block.Window() != adopted {
			t.Fatal("block did not land in adopted window")
		}
	}
	if _, err := source.ReturnWindow(ctx, transfer); !errors.Is(err, ErrPlacementChanged) {
		t.Fatalf("second adoption returned %v", err)
	}
}

type continuityBlock struct {
	restored         string
	started, proceed chan struct{}
}

func (*continuityBlock) Close() error { return nil }
func (*continuityBlock) Snapshot(_ context.Context, dst io.Writer) error {
	_, err := io.WriteString(dst, "fixture")
	return err
}
func (b *continuityBlock) RestoreSnapshot(_ context.Context, src io.Reader) error {
	data, err := io.ReadAll(src)
	b.restored = string(data)
	return err
}
func (b *continuityBlock) CallAPI(ctx context.Context, method string, _ json.RawMessage) (any, error) {
	close(b.started)
	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case <-b.proceed:
		return method, nil
	}
}

type testAPICall struct{ raw RawAPIAction }

func (c testAPICall) RawAPIAction() (RawAPIAction, error) { return c.raw, nil }

func TestClientOwnerTicketResumeAndBlockUndo(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	fixture := &continuityBlock{started: make(chan struct{}), proceed: make(chan struct{})}
	s, err := New(WithCreator("local", func(context.Context, BlockRecord) (BlockImplementation, error) { return fixture, nil }))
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
	if _, err = s.NewWindow(a.ID()); err != nil {
		t.Fatal(err)
	}
	if _, err = s.NewSplit(a.ID(), b.ID()); err != nil {
		t.Fatal(err)
	}
	if _, err = s.ConnectClient("owner"); err != nil {
		t.Fatal(err)
	}
	if err = s.SetOwner("owner"); err != nil {
		t.Fatal(err)
	}
	ticket, err := s.SubmitAPI(ctx, "", testAPICall{RawAPIAction{Target: b.ID(), Method: "status"}})
	if err != nil {
		t.Fatal(err)
	}
	select {
	case <-fixture.started:
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	s.DisconnectClient("owner", true)
	close(fixture.proceed)
	events, err := s.ConnectClient("owner")
	if err != nil {
		t.Fatal(err)
	}
	select {
	case result := <-events:
		if result.ID != ticket || result.Value != "status" || result.Err != nil {
			t.Fatal(result)
		}
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	if err = s.CloseBlock(b.ID()); err != nil {
		t.Fatal(err)
	}
	reopened, err := s.UndoBlockClose(ctx)
	if err != nil || reopened.ID() != b.ID() || s.Record().Windows[0].Tiled.Root.Split == nil {
		t.Fatalf("undo: %v", err)
	}
}

func TestSnapshotRecordRoundTrip(t *testing.T) {
	ctx := context.Background()
	creator := WithCreator("local", func(context.Context, BlockRecord) (BlockImplementation, error) { return &continuityBlock{}, nil })
	s, err := New(creator)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	block, err := s.NewBlock(ctx, "local.Terminal")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.NewWindow(block.ID()); err != nil {
		t.Fatal(err)
	}
	record, err := s.RecordWithSnapshots(ctx)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := json.Marshal(record)
	if err != nil {
		t.Fatal(err)
	}
	decoded, err := DecodeRecord(raw)
	if err != nil {
		t.Fatal(err)
	}
	restored, report, err := Restore(ctx, decoded, creator, WithSnapshotDecoder(func(_ context.Context, data []byte) error {
		if string(data) != "fixture" {
			t.Fatalf("decoded payload = %q", data)
		}
		return nil
	}))
	if err != nil {
		t.Fatal(err)
	}
	defer restored.Close()
	if len(report.SkippedBlocks) != 0 {
		t.Fatal(report)
	}
	if err := restored.WithBlock(block.ID(), func(b *Block) error {
		if b.impl.(*continuityBlock).restored != "fixture" {
			t.Fatal("payload not applied")
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}

func TestUndoFloatingBlockClose(t *testing.T) {
	ctx := context.Background()
	s, err := New(WithCreator("local", func(context.Context, BlockRecord) (BlockImplementation, error) {
		return &continuityBlock{}, nil
	}))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	tiled, err := s.NewBlock(ctx, "local.Terminal")
	if err != nil {
		t.Fatal(err)
	}
	window, err := s.NewWindow(tiled.ID())
	if err != nil {
		t.Fatal(err)
	}
	floating, err := s.NewBlock(ctx, "local.Terminal")
	if err != nil {
		t.Fatal(err)
	}
	rect := layout.FloatingRect{X: 0.1, Y: 0.1, W: 0.5, H: 0.5}
	if _, _, err := s.NewLayer(window.ID(), rect, &NodeRecord{BlockID: floating.ID()}, true); err != nil {
		t.Fatal(err)
	}
	if err := s.CloseBlock(floating.ID()); err != nil {
		t.Fatal(err)
	}
	reopened, err := s.UndoBlockClose(ctx)
	if err != nil {
		t.Fatal(err)
	}
	record := s.Record()
	if reopened.ID() != floating.ID() || len(record.Windows) != 1 || len(record.Windows[0].Floating) != 1 {
		t.Fatalf("undo did not restore the block to the floating layer: %+v", record.Windows)
	}
	layer := record.Windows[0].Floating[0]
	if layer.Root.BlockID != floating.ID() || layer.Rect == nil || *layer.Rect != (RectRecord{X: rect.X, Y: rect.Y, W: rect.W, H: rect.H}) {
		t.Fatalf("restored floating layer: %+v", layer)
	}
}
