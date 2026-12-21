package session

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"math"
	"reflect"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/rvabraham/spot/server/internal/layout"
	"github.com/rvabraham/spot/server/sdk/apitypes"
)

func TestApplySplitOptions(t *testing.T) {
	config, err := applySplitOptions(nil)
	if err != nil || config.direction != layout.Horizontal || config.side != layout.After || config.ratio != 0.5 || config.focus || config.anchor != nil {
		t.Fatalf("defaults = %#v, error = %v", config, err)
	}
	config, err = applySplitOptions(WithSplitDirection(layout.Vertical), WithSplitSide(layout.Before), WithSplitRatio(0.25), WithSplitFocus())
	if err != nil || config.direction != layout.Vertical || config.side != layout.Before || config.ratio != 0.25 || !config.focus {
		t.Fatalf("config = %#v, error = %v", config, err)
	}
	for _, option := range []SplitOption{WithSplitDirection(2), WithSplitSide(-1), WithSplitRatio(1)} {
		config, err := applySplitOptions(option)
		if !errors.Is(err, ErrValidation) || config != (splitConfig{}) {
			t.Fatalf("invalid option produced %#v, error = %v", config, err)
		}
	}
}

func TestNewSession(t *testing.T) {
	limiter := NewBlockLimiter(4)
	s, err := New(nil, WithBlockLimiter(limiter), WithMaxPanesPerWindow(-1), WithMaxWindowsPerSession(2),
		WithDefaultSessionLabel("Default"), WithSessionLabel(" Custom "), WithSessionLabel(" "))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.Close)
	if s.ID().IsZero() || s.Label() != "Custom" || s.defaultLabel != "Default" ||
		s.maxPanesPerWindow != 0 || s.maxWindowsPerSession != 2 || s.blockLimiter != limiter ||
		s.active != -1 || s.placementCond.L != &s.mu || s.ownerDeliveryCond.L != &s.ownerDeliveryMu {
		t.Fatal("unexpected session defaults or options")
	}
	value, err := s.Action(context.Background(), apitypes.BlockID{}, func(_ context.Context, active *Session, block *Block) (any, error) {
		return active.Label(), nil
	})
	if value != apitypes.Label("Custom") || err != nil {
		t.Fatalf("action = %v, %v", value, err)
	}
	var ctx context.Context
	failed, err := New(func(s *Session) error {
		ctx = s.ctx
		return nil
	}, WithSessionLabel("invalid\x00label"))
	if failed != nil || !errors.Is(err, ErrValidation) || !errors.Is(ctx.Err(), context.Canceled) {
		t.Fatalf("failed constructor returned session %p, error %v, context error %v", failed, err, ctx.Err())
	}
}

type closeBlockFunc func() error

func (f closeBlockFunc) Close() error { return f() }

type testEventBlock struct {
	closeBlockFunc
	events chan apitypes.SessionEventPayload
}

func (b testEventBlock) SessionEvent(_ context.Context, event apitypes.SessionEventPayload) {
	b.events <- event
}

func (b testEventBlock) Snapshot(_ context.Context, dst io.Writer) error {
	_, err := io.WriteString(dst, "block state")
	return err
}

func TestBlockLifecycleAndShutdown(t *testing.T) {
	s, err := New(WithBlockLimiter(NewBlockLimiter(1)))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.Close)
	closed := 0
	received := make(chan apitypes.SessionEventPayload, 2)
	if err := s.RegisterCreator("local", func(context.Context, BlockRecord) (BlockImplementation, error) {
		return testEventBlock{closeBlockFunc(func() error { closed++; return nil }), received}, nil
	}); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	block, err := s.NewBlock(ctx, "local.Terminal", WithBlockLabel(" First "))
	if err != nil || block.Label() != "First" {
		t.Fatalf("block = %v, %v", block, err)
	}
	if _, err := s.NewBlock(ctx, "local.Terminal"); !errors.Is(err, ErrLimitReached) {
		t.Fatalf("limit = %v", err)
	}
	value, err := s.Action(ctx, block.ID(), func(_ context.Context, _ *Session, target *Block) (any, error) {
		return target.ID(), nil
	})
	if err != nil || value != block.ID() {
		t.Fatalf("block action = %v, %v", value, err)
	}
	var snapshot strings.Builder
	if err := block.Snapshot(ctx, &snapshot); err != nil || snapshot.String() != "block state" {
		t.Fatalf("snapshot: %q, %v", snapshot.String(), err)
	}
	if _, err := s.SetLabel("Notify"); err != nil {
		t.Fatal(err)
	}
	select {
	case event := <-received:
		if _, ok := event.(apitypes.SessionViewChanged); !ok {
			t.Fatalf("mirrored event = %T", event)
		}
	case <-time.After(time.Second):
		t.Fatal("block did not receive the view event")
	}
	if err := s.CloseBlock(block.ID()); err != nil || closed != 1 {
		t.Fatalf("close block = %v, count %d", err, closed)
	}
	if _, err := s.NewBlock(ctx, "local.Terminal"); err != nil {
		t.Fatal(err)
	}
	events := make(chan apitypes.SessionEventPayload, 1)
	s.EventListener(events)
	s.Close()
	if _, ok := <-events; ok || closed != 2 {
		t.Fatalf("listener open = %v, closed blocks = %d", ok, closed)
	}
}

func TestSessionPlacementRecordRestoreAndUndo(t *testing.T) {
	ctx := context.Background()
	creator := WithCreator("local", func(_ context.Context, record BlockRecord) (BlockImplementation, error) {
		return closeBlockFunc(func() error { return nil }), nil
	})
	s, err := New(creator, WithSessionLabel("Workspace"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.Close)
	a, err := s.NewBlock(ctx, "local.Terminal", WithBlockOptions(map[string]string{"cwd": "/sandbox"}))
	if err != nil {
		t.Fatal(err)
	}
	b, err := s.NewBlock(ctx, "local.Terminal")
	if err != nil {
		t.Fatal(err)
	}
	w, err := s.NewWindow(a.ID(), WithLabel("Window"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.NewSplit(a.ID(), b.ID(), WithSplitDirection(layout.Vertical), WithSplitRatio(.35)); err != nil {
		t.Fatal(err)
	}
	if _, err := s.FocusBlock(a.ID()); err != nil {
		t.Fatal(err)
	}
	if moved, _ := s.FocusDirection(layout.Down); !moved || s.FocusedPlace().BlockID != b.ID() {
		t.Fatalf("directional pane = %+v", s.FocusedPlace())
	}
	if moved, _ := s.FocusPreviousPane(false); !moved || s.FocusedPlace().BlockID != a.ID() {
		t.Fatalf("previous pane = %+v", s.FocusedPlace())
	}
	if moved, _ := s.FocusNextPane(false); !moved || s.FocusedPlace().BlockID != b.ID() {
		t.Fatalf("next pane = %+v", s.FocusedPlace())
	}
	split := s.Record().Windows[0].Tiled.Root.Split
	if _, err := s.ResizeSplit(w.ID(), split.SplitID, .45); err != nil {
		t.Fatal(err)
	}
	if _, err := s.ZoomBlock(b.ID(), true); err != nil {
		t.Fatal(err)
	}
	record := s.Record()
	if !record.Windows[0].Zoomed || record.Windows[0].Tiled.Root.Split.Ratio != .45 {
		t.Fatalf("zoom/resize = %+v", record.Windows[0])
	}
	encoded, err := json.Marshal(record)
	if err != nil {
		t.Fatal(err)
	}
	decoded, err := DecodeRecord(encoded)
	if err != nil {
		t.Fatal(err)
	}
	restored, report, err := Restore(ctx, decoded, creator)
	if err != nil || len(report.SkippedBlocks)+len(report.SkippedWindows) != 0 {
		t.Fatalf("restore: %+v %v", report, err)
	}
	t.Cleanup(restored.Close)
	roundtrip, err := json.Marshal(restored.Record())
	if err != nil || string(roundtrip) != string(encoded) {
		t.Fatalf("roundtrip = %s, %v; want %s", roundtrip, err, encoded)
	}
	if _, err := restored.CloseWindow(w.ID()); err != nil {
		t.Fatal(err)
	}
	if len(restored.Record().Windows) != 0 || len(restored.Record().Blocks) != 0 {
		t.Fatal("close left visible blocks or windows")
	}
	reopened, err := restored.UndoClose(ctx)
	if err != nil || reopened.ID() != w.ID() || restored.FocusedPlace().BlockID != b.ID() {
		t.Fatalf("undo = %+v, %v", reopened, err)
	}
	if _, err := restored.DetachBlock(b.ID()); err != nil {
		t.Fatal(err)
	}
	if restored.FocusedPlace().BlockID != a.ID() || restored.Record().Windows[0].Tiled.Root.BlockID != a.ID() {
		t.Fatal("detach did not collapse split and refocus")
	}
	if _, err := restored.NewSplit(a.ID(), b.ID()); err != nil {
		t.Fatal(err)
	}
}

func TestSetLabel(t *testing.T) {
	var events []apitypes.SessionEventPayload
	s := Session{
		label: "Default", defaultLabel: "Default",
		listeners: map[[16]byte]eventListener{
			{}: {deliver: func(event apitypes.SessionEventPayload) { events = append(events, event) }},
		},
	}
	for _, step := range []struct {
		label string
		rev   uint64
		want  apitypes.Label
	}{
		{"  First\t", 1, "First"},
		{"First", 1, "First"},
		{"  ", 2, "Default"},
	} {
		revision, err := s.SetLabel(apitypes.Label(step.label))
		if err != nil || revision != step.rev || s.Label() != step.want {
			t.Fatalf("SetLabel(%q) = %d, %v; label %q", step.label, revision, err, s.Label())
		}
	}
	if _, err := s.SetLabel("a\x00b"); !errors.Is(err, ErrValidation) {
		t.Fatalf("invalid label error = %v", err)
	}
	want := []apitypes.SessionEventPayload{
		apitypes.SessionLabelChanged{Label: "First"},
		apitypes.SessionViewChanged{Revision: 1},
		apitypes.SessionLabelChanged{Label: "Default"},
		apitypes.SessionViewChanged{Revision: 2},
	}
	if !reflect.DeepEqual(events, want) {
		t.Fatalf("events = %#v, want %#v", events, want)
	}
}

func TestBlockLimiter(t *testing.T) {
	if err := NewBlockLimiter(0).acquire(); err != nil {
		t.Fatalf("unlimited acquire: %v", err)
	}
	l := NewBlockLimiter(1)
	l.release()
	if err := l.acquire(); err != nil {
		t.Fatal(err)
	}
	if err := l.acquire(); !errors.Is(err, ErrLimitReached) {
		t.Fatalf("over-limit acquire = %v", err)
	}
	l.release()
	if err := l.acquire(); err != nil {
		t.Fatalf("acquire after release: %v", err)
	}
}

func TestWindowOptions(t *testing.T) {
	var id apitypes.WindowID
	config, err := applyWindowOptions(id, nil, WithLabel("  "), WithWindowFocus(false))
	if err != nil || config.label != "Window 00000000" || config.focus {
		t.Fatalf("config = %+v, err = %v", config, err)
	}
	_, err = applyWindowOptions(id, WithLabel(apitypes.Label(strings.Repeat("é", 129))))
	if !errors.Is(err, ErrValidation) || err.Error() != "label must be at most 128 characters" {
		t.Fatalf("over-length label error = %v", err)
	}
}

func TestLayoutReqValidate(t *testing.T) {
	valid := &LayoutReq{Block: &BlockCreateReq{Flavor: "org.example.Shell_1"}}
	badFlavor := &LayoutReq{Block: &BlockCreateReq{Flavor: "org.Example.shell"}}
	req := &LayoutReq{Split: &LayoutSplitReq{
		Direction: layout.Vertical, Before: valid, After: valid,
	}}
	if err := req.Validate(); err != nil {
		t.Fatal(err)
	}
	req.Split.After = nil
	if err := req.Validate(); !errors.Is(err, ErrValidation) || err.Error() != "layout split after child is required" {
		t.Fatalf("missing child error = %v", err)
	}
	req.Split.After = badFlavor
	if err := req.Validate(); !errors.Is(err, ErrValidation) || !errors.Is(err, ErrInvalidBlockFlavor) ||
		err.Error() != `layout split after: invalid block flavor: "org.Example.shell"` {
		t.Fatalf("invalid child error = %v", err)
	}
}

func TestNormalizedSplitRatio(t *testing.T) {
	for _, tc := range []struct{ ratio, want float64 }{{0, 0.5}, {0.2, 0.2}} {
		if got, err := normalizedSplitRatio(tc.ratio); err != nil || got != tc.want {
			t.Fatalf("normalizedSplitRatio(%v) = %v, %v", tc.ratio, got, err)
		}
	}
	for _, invalid := range []float64{-0.1, 1, math.NaN(), math.Inf(1)} {
		if _, err := normalizedSplitRatio(invalid); !errors.Is(err, ErrValidation) {
			t.Fatalf("normalizedSplitRatio(%v) error = %v", invalid, err)
		}
	}
}

func TestEventListener(t *testing.T) {
	var s Session
	events := make(chan apitypes.SessionEventPayload, 1)
	cancel := s.EventListener(events)
	s.emitEvent(apitypes.SessionViewChanged{Revision: 1})
	s.emitEvent(apitypes.SessionViewChanged{Revision: 2})
	if got := <-events; got != (apitypes.SessionViewChanged{Revision: 1}) {
		t.Fatalf("first event = %#v", got)
	}
	cancel()
	cancel()
	s.emitEvent(apitypes.SessionViewChanged{Revision: 3})
	select {
	case got := <-events:
		t.Fatalf("unexpected event or channel close: %#v", got)
	default:
	}

	s.state = 1
	s.EventListener(events)()
	if _, open := <-events; open {
		t.Fatal("a closing session should close the rejected channel")
	}
}

func TestWindowsSnapshot(t *testing.T) {
	record, err := DecodeRecord([]byte(`{"version":1,"windows":[
		{"window_id":"window:00000000-0000-7000-8000-000000000001"},
		{"window_id":"window:00000000-0000-7000-8000-000000000002"}
	]}`))
	if err != nil {
		t.Fatal(err)
	}
	first, second := &Window{id: record.Windows[0].WindowID}, &Window{id: record.Windows[1].WindowID}
	s := Session{windows: []*Window{first, second}, active: 1}
	snapshot := s.Windows()
	s.windows[0] = second
	if got := slices.Collect(snapshot); !slices.Equal(got, []*Window{first, second}) {
		t.Fatalf("snapshot changed with session data: %v", got)
	}
	if s.FocusedWindow() != second || s.Window(second.id) != second || s.Window(first.id) != nil {
		t.Fatal("window lookup did not use the current list")
	}
}

func TestWindowSnapshotRestoresIndependentIndexes(t *testing.T) {
	layerID := apitypes.NewLayerID()
	w := &Window{
		label: "Original", layerIDs: map[layout.LayerID]apitypes.LayerID{2: layerID},
		splitIDs:     map[layout.SplitID]apitypes.SplitID{3: apitypes.NewSplitID()},
		lastFocused:  map[layout.LayerID]apitypes.BlockID{2: {}},
		recentLayers: []layout.LayerID{2}, focused: layout.PaneRef{LayerID: 2},
	}
	snapshot := w.snapshot()
	w.unregisterLayerLocked(2)
	delete(w.splitIDs, 3)
	w.label, w.focused = "Changed", layout.PaneRef{}
	w.restoreSnapshotLocked(snapshot)
	if w.label != "Original" || w.layerIDs[2] != layerID || w.splitIDs[3].IsZero() ||
		len(w.lastFocused) != 1 || !slices.Equal(w.recentLayers, []layout.LayerID{2}) || w.focused.LayerID != 2 {
		t.Fatal("snapshot did not restore window state")
	}
	w.recentLayers[0] = 9
	w.unregisterLayerLocked(2)
	if snapshot.layerIDs[2] != layerID || snapshot.recentLayers[0] != 2 {
		t.Fatal("restored state aliases its snapshot")
	}
}

func TestWindowUnregisterLayer(t *testing.T) {
	w := &Window{
		layerIDs:     make(map[layout.LayerID]apitypes.LayerID),
		lastFocused:  map[layout.LayerID]apitypes.BlockID{2: {}},
		recentLayers: []layout.LayerID{2, 3, 2},
	}
	if id := w.registerLayerLocked(2); id.IsZero() || w.layerIDs[2] != id {
		t.Fatalf("layer ID not registered: %v", id)
	}
	w.unregisterLayerLocked(2)
	if _, exists := w.lastFocused[2]; exists || !w.layerIDs[2].IsZero() ||
		!slices.Equal(w.recentLayers, []layout.LayerID{3}) {
		t.Fatal("unregistered layer remains in the window indexes")
	}
}

func TestPlacementErrors(t *testing.T) {
	missing := &BlockPlacementError{}
	if !errors.Is(missing, ErrBlockNotFound) {
		t.Fatal("missing placement does not wrap block-not-found")
	}
	multiple := &BlockPlacementError{Count: 2}
	if errors.Is(multiple, ErrBlockNotFound) || !strings.HasSuffix(multiple.Error(), " has 2 window placements") {
		t.Fatalf("multiple placements: %v", multiple)
	}
	closed := &windowClosedError{}
	err := placementChangedf("moving pane: %w", closed)
	if !errors.Is(err, ErrPlacementChanged) || !errors.Is(err, closed) {
		t.Fatalf("placement error lost identity or cause: %v", err)
	}
}

func TestSetWindowLabel(t *testing.T) {
	window := &Window{label: "Before"}
	s := Session{windows: []*Window{window}}
	events := make(chan apitypes.SessionEventPayload, 4)
	defer s.EventListener(events)()
	revision, err := s.SetWindowLabel(window.id, " Renamed ")
	if err != nil || revision != 1 || window.Label() != "Renamed" {
		t.Fatalf("rename: revision %d, label %q, error %v", revision, window.Label(), err)
	}
	if first, second := <-events, <-events; first != (apitypes.WindowLabelChanged{WindowID: window.id, Label: "Renamed"}) ||
		second != (apitypes.SessionViewChanged{Revision: 1}) {
		t.Fatalf("unexpected rename events: %v, %v", first, second)
	}
	if revision, err := s.SetWindowLabel(window.id, "Renamed"); err != nil || revision != 1 || len(events) != 0 {
		t.Fatalf("no-op rename: revision %d, error %v, pending events %d", revision, err, len(events))
	}
	if revision, err := s.SetWindowLabel(window.id, " "); err != nil || revision != 2 || window.Label() != defaultWindowLabel(window.id) {
		t.Fatalf("reset: revision %d, label %q, error %v", revision, window.Label(), err)
	}
	window.closing.Store(true)
	if _, err := s.SetWindowLabel(window.id, "Ignored"); !errors.Is(err, ErrWindowClosing) {
		t.Fatalf("closing window error = %v", err)
	}
}

func TestWindowFocus(t *testing.T) {
	record, err := DecodeRecord([]byte(`{"version":1,"windows":[
		{"window_id":"window:00000000-0000-7000-8000-000000000001"},
		{"window_id":"window:00000000-0000-7000-8000-000000000002"}
	]}`))
	if err != nil {
		t.Fatal(err)
	}
	first, second := record.Windows[0].WindowID, record.Windows[1].WindowID
	s := Session{windows: []*Window{{id: first}, {id: second}}, publishedActiveWindowID: first}
	var events []apitypes.SessionEventPayload
	s.EventListenerFunc(func(event apitypes.SessionEventPayload) { events = append(events, event) })
	if changed, revision := s.FocusPreviousWindow(false); changed || revision != 0 {
		t.Fatalf("without wrap: changed %v, revision %d", changed, revision)
	}
	if changed, revision := s.FocusPreviousWindow(true); !changed || revision != 1 {
		t.Fatalf("with wrap: changed %v, revision %d", changed, revision)
	}
	if revision, err := s.FocusWindow(first); err != nil || revision != 2 {
		t.Fatalf("FocusWindow: revision %d, error %v", revision, err)
	}
	if revision, err := s.FocusWindow(first); err != nil || revision != 2 {
		t.Fatalf("FocusWindow without change: revision %d, error %v", revision, err)
	}
	want := []apitypes.SessionEventPayload{
		apitypes.ActiveWindowChanged{WindowID: second}, apitypes.SessionViewChanged{Revision: 1},
		apitypes.ActiveWindowChanged{WindowID: first}, apitypes.SessionViewChanged{Revision: 2},
	}
	if !slices.Equal(events, want) {
		t.Fatalf("focus events = %#v, want %#v", events, want)
	}
}

func TestRemoveWindowLocked(t *testing.T) {
	first, second, third := &Window{}, &Window{}, &Window{}
	s := Session{windows: []*Window{first, second, third}, active: 1}
	var events []apitypes.SessionEventPayload
	s.EventListenerFunc(func(event apitypes.SessionEventPayload) { events = append(events, event) })
	if !s.removeWindowLocked(first) || s.active != 0 || s.windows[s.active] != second {
		t.Fatal("removing the preceding window lost focus")
	}
	if s.removeWindowLocked(first) || !s.removeWindowLocked(second) || s.active != 0 || s.windows[s.active] != third {
		t.Fatal("removing the active window did not select its successor")
	}
	if !s.removeWindowLocked(third) || s.active != -1 || len(s.windows) != 0 {
		t.Fatal("removing the final window left an active index")
	}
	if !slices.Equal(events, []apitypes.SessionEventPayload{
		apitypes.WindowClosed{}, apitypes.WindowClosed{}, apitypes.WindowClosed{},
	}) || s.viewRevision != 0 {
		t.Fatalf("events = %v, revision = %d", events, s.viewRevision)
	}
}

func TestForEachBounded(t *testing.T) {
	var active, peak atomic.Int32
	visited := make([]bool, 12)
	forEachBounded(len(visited), 2, func(index int) {
		concurrent := active.Add(1)
		for previous := peak.Load(); concurrent > previous && !peak.CompareAndSwap(previous, concurrent); previous = peak.Load() {
		}
		visited[index] = true
		active.Add(-1)
	})
	if slices.Contains(visited, false) || peak.Load() > 2 {
		t.Fatalf("visited = %v, peak = %d", visited, peak.Load())
	}
}

func TestInsertWindowLocked(t *testing.T) {
	s := Session{active: -1, maxWindowsPerSession: 2}
	var events []apitypes.SessionEventPayload
	s.EventListenerFunc(func(event apitypes.SessionEventPayload) { events = append(events, event) })
	first, second := &Window{label: "First"}, &Window{label: "Second"}
	s.insertWindowLocked(first, 3)
	if s.active != 0 || s.windows[0] != first || s.windowLimitErrLocked() != nil {
		t.Fatal("first insert did not become active or reached the limit early")
	}
	s.insertWindowLocked(second, -1)
	if s.active != 1 || s.windows[0] != second || s.windows[s.active] != first {
		t.Fatal("prepending a window did not retain the previous active window")
	}
	if !errors.Is(s.windowLimitErrLocked(), ErrLimitReached) {
		t.Fatal("window limit was not enforced")
	}
	if !slices.Equal(events, []apitypes.SessionEventPayload{
		apitypes.WindowCreated{Label: "First"}, apitypes.WindowCreated{Label: "Second"},
	}) {
		t.Fatalf("creation events = %#v", events)
	}
}

func TestMoveWindow(t *testing.T) {
	record, err := DecodeRecord([]byte(`{"version":1,"windows":[
		{"window_id":"window:00000000-0000-7000-8000-000000000001"},
		{"window_id":"window:00000000-0000-7000-8000-000000000002"},
		{"window_id":"window:00000000-0000-7000-8000-000000000003"}
	]}`))
	if err != nil {
		t.Fatal(err)
	}
	first := &Window{id: record.Windows[0].WindowID}
	second := &Window{id: record.Windows[1].WindowID}
	third := &Window{id: record.Windows[2].WindowID}
	s := Session{windows: []*Window{first, second, third}, active: 1, publishedActiveWindowID: second.id}
	var events []apitypes.SessionEventPayload
	s.EventListenerFunc(func(event apitypes.SessionEventPayload) { events = append(events, event) })

	if rev, err := s.MoveWindow(first.id, third.id); rev != 1 || err != nil {
		t.Fatalf("move before: revision %d, error %v", rev, err)
	}
	if !slices.Equal(s.windows, []*Window{second, first, third}) || s.FocusedWindow() != second {
		t.Fatal("move before changed the active window or produced the wrong order")
	}
	if rev, err := s.MoveWindow(second.id, apitypes.WindowID{}); rev != 2 || err != nil {
		t.Fatalf("move to end: revision %d, error %v", rev, err)
	}
	if rev, err := s.MoveWindow(second.id, apitypes.WindowID{}); rev != 2 || err != nil {
		t.Fatalf("no-op move: revision %d, error %v", rev, err)
	}
	first.closing.Store(true)
	if _, err := s.MoveWindow(second.id, first.id); !errors.Is(err, ErrWindowClosing) {
		t.Fatalf("move before closing window: %v", err)
	}
	if !slices.Equal(s.windows, []*Window{first, third, second}) || s.FocusedWindow() != second {
		t.Fatal("move to end changed the active window or produced the wrong order")
	}
	if !slices.Equal(events, []apitypes.SessionEventPayload{
		apitypes.SessionViewChanged{Revision: 1}, apitypes.SessionViewChanged{Revision: 2},
	}) {
		t.Fatalf("move events = %#v", events)
	}
}

func TestRemoveWindowForCloseLocked(t *testing.T) {
	record, err := DecodeRecord([]byte(`{"version":1,"windows":[
		{"window_id":"window:00000000-0000-7000-8000-000000000001"},
		{"window_id":"window:00000000-0000-7000-8000-000000000002"},
		{"window_id":"window:00000000-0000-7000-8000-000000000003"}
	]}`))
	if err != nil {
		t.Fatal(err)
	}
	first := &Window{id: record.Windows[0].WindowID}
	second := &Window{id: record.Windows[1].WindowID}
	third := &Window{id: record.Windows[2].WindowID}
	s := Session{windows: []*Window{first, second, third}, active: 1}
	if !s.removeWindowForCloseLocked(second, []FocusPlace{{WindowID: second.id}, {WindowID: first.id}}) ||
		s.FocusedWindow() != first {
		t.Fatal("closing the active window did not follow focus history")
	}
}

func TestBlocksAndLabels(t *testing.T) {
	record, err := DecodeRecord([]byte(`{"version":1,"blocks":[
		{"block_id":"block:00000000-0000-7000-8000-000000000001"},
		{"block_id":"block:00000000-0000-7000-8000-000000000002"},
		{"block_id":"block:00000000-0000-7000-8000-000000000003"}
	]}`))
	if err != nil {
		t.Fatal(err)
	}
	first, second, third := record.Blocks[0].BlockID, record.Blocks[1].BlockID, record.Blocks[2].BlockID
	s := Session{active: -1}
	placed := &Block{session: &s, id: first, placement: blockPlaced}
	detached := &Block{session: &s, id: second}
	s.blocks = map[apitypes.BlockID]*Block{second: detached, first: placed, third: {id: third, state: 1}}
	snapshot := s.Blocks()
	delete(s.blocks, second)
	if got := slices.Collect(snapshot); !slices.Equal(got, []*Block{placed, detached}) {
		t.Fatalf("block snapshot = %v", got)
	}
	s.blocks[second] = detached
	if rev, err := s.SetBlockLabel(second, " Detached "); rev != 0 || err != nil || detached.Label() != "Detached" {
		t.Fatalf("detached label = %q, revision %d, error %v", detached.Label(), rev, err)
	}
	if rev, err := s.SetBlockLabel(first, " Placed "); rev != 1 || err != nil || placed.Label() != "Placed" {
		t.Fatalf("placed label = %q, revision %d, error %v", placed.Label(), rev, err)
	}
	if _, err := s.SetBlockLabel(third, "Closed"); !errors.Is(err, ErrBlockNotFound) {
		t.Fatalf("closed block label error = %v", err)
	}
}

func TestApplyBlockOptions(t *testing.T) {
	config, err := applyBlockOptions(nil, WithBlockLabel(" First "), WithBlockOptions(17), WithBlockLabel(" "), withPlacementHold())
	if err != nil || config.label != "" || config.options != 17 || !config.placementHold {
		t.Fatalf("config = %#v, error = %v", config, err)
	}
	config, err = applyBlockOptions(WithBlockOptions(17), WithBlockLabel("invalid\x00label"))
	if err == nil || config.options != nil {
		t.Fatalf("invalid label returned config = %#v, error = %v", config, err)
	}
}

func TestBlockCallGate(t *testing.T) {
	s := Session{}
	block := Block{attached: true}
	s.mu.Lock()
	if !s.admitSnapshotLocked(context.Background(), &block) || !s.enterCallLocked(&block) || !s.enterCallLocked(&block) {
		t.Fatal("open block rejected snapshot or call")
	}
	drained := make(chan struct{})
	block.gate.drained = drained
	block.gate.waiting.Store(true)
	s.mu.Unlock()
	s.exitCall(&block)
	select {
	case <-drained:
		t.Fatal("snapshot drained with a call outstanding")
	default:
	}
	s.exitCall(&block)
	select {
	case <-drained:
	default:
		t.Fatal("snapshot did not drain after final call")
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.admitSnapshotLocked(ctx, &block) {
		t.Fatal("admitted a snapshot with a cancelled context")
	}
	block.state = 1
	if s.enterCallLocked(&block) {
		t.Fatal("admitted call after block closed")
	}
}

func TestDetachBlockRaceResult(t *testing.T) {
	id := apitypes.BlockID{}
	block := &Block{id: id, placement: blockPlaced}
	s := Session{viewRevision: 17, blocks: map[apitypes.BlockID]*Block{id: block}}
	for _, tc := range []struct {
		placement blockPlacementState
		state     blockState
		revision  uint64
		err       error
	}{
		{blockPlaced, 0, 0, ErrPlacementChanged},
		{blockDetached, 0, 17, nil},
		{blockPlacing, 0, 0, ErrBlockPlacing},
		{blockPlaced, 1, 0, ErrBlockNotFound},
	} {
		block.placement, block.state = tc.placement, tc.state
		revision, err := s.detachBlockRaceResult(id, ErrPlacementChanged)
		if revision != tc.revision || !errors.Is(err, tc.err) {
			t.Fatalf("placement %d, state %d: revision %d, error %v", tc.placement, tc.state, revision, err)
		}
	}
}
