package session

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"slices"

	"github.com/rvabraham/spot/server/internal/layout"
	"github.com/rvabraham/spot/server/sdk/apitypes"
)

const recordVersion = 1

// ? Sentinel name inferred from the message and %w wrapping.
var ErrNewerRecord = errors.New("a newer version of Spot wrote the session record")

type Record struct {
	Version        int                `json:"version"`
	SessionID      apitypes.SessionID `json:"session_id"`
	Label          apitypes.Label     `json:"label,omitzero"`
	DefaultLabel   apitypes.Label     `json:"default_label,omitzero"`
	ViewRevision   uint64             `json:"view_revision,omitzero"`
	ActiveWindowID apitypes.WindowID  `json:"active_window_id,omitzero"`
	Windows        []WindowRecord     `json:"windows,omitempty"`
	Blocks         []BlockRecord      `json:"blocks,omitempty"`
}

type WindowRecord struct {
	WindowID           apitypes.WindowID  `json:"window_id"`
	Label              apitypes.Label     `json:"label,omitzero"`
	FocusedBlockID     apitypes.BlockID   `json:"focused_block_id,omitzero"`
	Zoomed             bool               `json:"zoomed,omitzero"`
	TiledZoomedBlockID apitypes.BlockID   `json:"tiled_zoomed_block_id,omitzero"`
	Tiled              LayerRecord        `json:"tiled"`
	Floating           []LayerRecord      `json:"floating,omitempty"`
	RecentLayerIDs     []apitypes.LayerID `json:"recent_layer_ids,omitempty"`
}

type LayerRecord struct {
	LayerID            apitypes.LayerID    `json:"layer_id"`
	Rect               *RectRecord         `json:"rect,omitempty"`
	State              apitypes.LayerState `json:"state,omitzero"`
	LastFocusedBlockID apitypes.BlockID    `json:"last_focused_block_id,omitzero"`
	Root               *NodeRecord         `json:"root,omitempty"`
}

type RectRecord struct {
	X float64 `json:"x"`
	Y float64 `json:"y"`
	W float64 `json:"w"`
	H float64 `json:"h"`
}

type NodeRecord struct {
	BlockID apitypes.BlockID `json:"block_id,omitzero"`
	Split   *SplitRecord     `json:"split,omitempty"`
}

type SplitRecord struct {
	SplitID   apitypes.SplitID `json:"split_id"`
	Direction string           `json:"direction"`
	Ratio     float64          `json:"ratio"`
	Before    *NodeRecord      `json:"before"`
	After     *NodeRecord      `json:"after"`
}

type BlockRecord struct {
	BlockID     apitypes.BlockID `json:"block_id"`
	CreatorName string           `json:"creator_name"`
	Flavor      string           `json:"flavor,omitempty"`
	Label       apitypes.Label   `json:"label,omitzero"`
	HostID      string           `json:"host_id,omitempty"`
	Host        string           `json:"host,omitempty"`
	Owner       string           `json:"-"`
	// ? Use the standard library's raw JSON representation in this module.
	Options       json.RawMessage `json:"options,omitempty"`
	Snapshot      []byte          `json:"snapshot,omitempty"`
	TerminalState *TerminalState  `json:"-"`
}

type TerminalState struct {
	Version int    `json:"version"`
	CWD     string `json:"process_cwd"`
	Size    struct {
		Cols int `json:"cols"`
		Rows int `json:"rows"`
	} `json:"size"`
	Theme  json.RawMessage `json:"theme"`
	Resume json.RawMessage `json:"program_resume,omitempty"`
}

func (s *Session) RecordWithTerminalState(clean bool) Record {
	record := s.Record()
	for i := range record.Blocks {
		block := &record.Blocks[i]
		_ = s.WithBlockImplementation(block.BlockID, func(impl BlockImplementation) error {
			if terminal, ok := impl.(interface{ TerminalState(bool) *TerminalState }); ok {
				block.TerminalState = terminal.TerminalState(clean)
			}
			return nil
		})
	}
	return record
}

const maxSnapshotBytes = 64 << 20

type snapshotBuffer struct{ bytes.Buffer }

func (b *snapshotBuffer) Write(p []byte) (int, error) {
	if len(p) > maxSnapshotBytes-b.Len() {
		return 0, errors.New("snapshot exceeds record limit")
	}
	return b.Buffer.Write(p)
}

func (s *Session) RecordWithSnapshots(ctx context.Context) (Record, error) {
	record := s.Record()
	for i := range record.Blocks {
		s.mu.RLock()
		block := s.blocks[record.Blocks[i].BlockID]
		s.mu.RUnlock()
		if block == nil {
			return Record{}, ErrBlockNotFound
		}
		if _, ok := block.impl.(BlockSnapshotWriter); !ok {
			continue
		}
		var payload snapshotBuffer
		if err := block.Snapshot(ctx, &payload); err != nil {
			return Record{}, err
		}
		record.Blocks[i].Snapshot = payload.Bytes()
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.state != 0 || s.viewRevision != record.ViewRevision {
		return Record{}, errors.New("session changed during snapshot")
	}
	return record, ctx.Err()
}

// ? The compatible module uses encoding/json; Spot calls encoding/json/v2.
func DecodeRecord(data []byte) (*Record, error) {
	var header struct {
		Version int `json:"version"`
	}
	if err := json.Unmarshal(data, &header); err != nil {
		return nil, fmt.Errorf("decoding session record: %w", err)
	}
	if err := checkRecordVersion(header.Version); err != nil {
		return nil, err
	}
	var record Record
	if err := json.Unmarshal(data, &record); err != nil {
		return nil, fmt.Errorf("decoding session record: %w", err)
	}
	return &record, nil
}

func checkRecordVersion(version int) error {
	switch {
	case version == recordVersion:
		return nil
	case version < recordVersion:
		return fmt.Errorf("session record has version %d, but this build reads only version %d", version, recordVersion)
	default:
		return fmt.Errorf("%w: it has version %d, but this build reads only version %d", ErrNewerRecord, version, recordVersion)
	}
}

func (b *Block) recordLocked() BlockRecord {
	return BlockRecord{BlockID: b.id, CreatorName: b.creatorName, Flavor: b.flavor, Label: b.label, HostID: b.hostID, Host: b.host, Owner: b.owner, Options: slices.Clone(b.options)}
}

func (s *Session) Record() Record {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.recordLocked()
}

func (s *Session) recordLocked() Record {
	record := Record{Version: recordVersion, SessionID: s.id, Label: s.label, DefaultLabel: s.defaultLabel, ViewRevision: s.viewRevision}
	if s.active >= 0 && s.active < len(s.windows) {
		record.ActiveWindowID = s.windows[s.active].id
	}
	for _, window := range s.windows {
		record.Windows = append(record.Windows, window.record())
	}
	for _, block := range s.blocksSnapshotLocked() {
		record.Blocks = append(record.Blocks, block.recordLocked())
	}
	s.checkClosingBlocksLeftOutLocked(record.Blocks)
	return record
}

// ? The fixture reports registry invariant violations through slog rather than Spot markers.
func (s *Session) checkClosingBlocksLeftOutLocked(records []BlockRecord) {
	for _, record := range records {
		if block := s.blocks[record.BlockID]; block != nil && block.state != 0 {
			slog.Error("closing block included in session record", "block_id", record.BlockID)
		}
	}
}

func (w *Window) record() WindowRecord {
	w.mu.RLock()
	defer w.mu.RUnlock()
	return w.view()
}

// ? The fixture view retains the persisted pane tree rather than SDK view geometry.
func (w *Window) view() WindowRecord {
	focused, _ := w.focusedBlockLocked()
	record := WindowRecord{WindowID: w.id, Label: w.label, FocusedBlockID: focused, TiledZoomedBlockID: w.tiledZoom,
		Zoomed: w.zoomVisibleFocusLocked()}
	for _, layer := range w.layout.Trees() {
		item := LayerRecord{LayerID: w.layerIDs[layer.ID], LastFocusedBlockID: w.lastFocused[layer.ID], Root: layoutNode(layer.Root, w.splitIDs)}
		if layer.ID == 0 {
			record.Tiled = item
		} else {
			item.Rect = &RectRecord{X: layer.Rect.X, Y: layer.Rect.Y, W: layer.Rect.W, H: layer.Rect.H}
			// ? Only normal and minimized are reconstructed here.
			if layer.State != 0 {
				item.State = "minimized"
			}
			record.Floating = append(record.Floating, item)
		}
	}
	for _, id := range w.recentLayers {
		if public := w.layerIDs[id]; !public.IsZero() {
			record.RecentLayerIDs = append(record.RecentLayerIDs, public)
		}
	}
	return record
}

func nodeRecord(tree *paneTree, ids map[layout.SplitID]apitypes.SplitID) *NodeRecord {
	if tree == nil {
		return nil
	}
	if tree.Split == nil {
		return &NodeRecord{BlockID: tree.Value}
	}
	split := tree.Split
	return &NodeRecord{Split: &SplitRecord{SplitID: ids[split.ID], Direction: split.Direction.String(), Ratio: split.Ratio,
		Before: nodeRecord(split.Before, ids), After: nodeRecord(split.After, ids)}}
}
