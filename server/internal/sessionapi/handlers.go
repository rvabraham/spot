package sessionapi

import (
	"github.com/rvabraham/spot/server/internal/layout"
	"github.com/rvabraham/spot/server/internal/session"
	"github.com/rvabraham/spot/server/sdk/apitypes"
)

func CloseLayer(s *session.Session, id apitypes.LayerID) (uint64, error) {
	if err := requireID(id, "layer_id"); err != nil {
		return 0, err
	}
	return s.CloseLayer(id)
}

func DetachBlock(s *session.Session, id apitypes.BlockID) (uint64, error) {
	if err := requireID(id, "block_id"); err != nil {
		return 0, err
	}
	return s.DetachBlock(id)
}

func FocusBlock(s *session.Session, id apitypes.BlockID) (uint64, error) {
	if err := requireID(id, "block_id"); err != nil {
		return 0, err
	}
	return s.FocusBlock(id)
}

func FocusWindow(s *session.Session, id apitypes.WindowID) (uint64, error) {
	if err := requireID(id, "window_id"); err != nil {
		return 0, err
	}
	return s.FocusWindow(id)
}

func FocusDirection(s *session.Session, direction string, wrap bool) (uint64, error) {
	if err := (FocusDirectionInput{direction}).Validate(); err != nil {
		return 0, err
	}
	var dir layout.Direction
	switch direction {
	case "left":
		dir = layout.Left
	case "right":
		dir = layout.Right
	case "up":
		dir = layout.Up
	case "down":
		dir = layout.Down
	}
	_, rev := s.FocusDirection(dir, wrap)
	return rev, nil
}

func FocusNextPane(s *session.Session, wrap bool) (bool, uint64) {
	return s.FocusNextPane(wrap)
}

func FocusPreviousPane(s *session.Session, wrap bool) (bool, uint64) {
	return s.FocusPreviousPane(wrap)
}

func FocusNextWindow(s *session.Session, wrap bool) (bool, uint64) {
	return s.FocusNextWindow(wrap)
}

func FocusPreviousWindow(s *session.Session, wrap bool) (bool, uint64) {
	return s.FocusPreviousWindow(wrap)
}

func MoveWindow(s *session.Session, id, before apitypes.WindowID) (uint64, error) {
	if err := requireID(id, "window_id"); err != nil {
		return 0, err
	}
	if id == before {
		return 0, validationErrorf("before_window_id must differ from window_id")
	}
	return s.MoveWindow(id, before)
}

func ResizePane(s *session.Session, before, after apitypes.BlockID, direction string, ratio float64) (uint64, error) {
	if err := (ResizePaneInput{before, after, direction, ratio}).Validate(); err != nil {
		return 0, err
	}
	if direction == "vertical" {
		return s.ResizePane(before, after, layout.Vertical, ratio)
	}
	return s.ResizePane(before, after, layout.Horizontal, ratio)
}

func SetLabel(s *session.Session, label apitypes.Label) (uint64, error) {
	if err := ValidateWindowLabel(label); err != nil {
		return 0, err
	}
	return s.SetLabel(label)
}

func SetBlockLabel(s *session.Session, id apitypes.BlockID, label apitypes.Label) (uint64, error) {
	if err := requireID(id, "block_id"); err != nil {
		return 0, err
	}
	if err := ValidateWindowLabel(label); err != nil {
		return 0, err
	}
	return s.SetBlockLabel(id, label)
}

func SetWindowLabel(s *session.Session, id apitypes.WindowID, label apitypes.Label) (uint64, error) {
	if err := requireID(id, "window_id"); err != nil {
		return 0, err
	}
	if err := ValidateWindowLabel(label); err != nil {
		return 0, err
	}
	return s.SetWindowLabel(id, label)
}

func SwapBlocks(s *session.Session, first, second apitypes.BlockID) (uint64, error) {
	if err := validatePair(first, second, "block_id", "other_block_id"); err != nil {
		return 0, err
	}
	return s.SwapBlocks(first, second)
}

func ResizeLayer(s *session.Session, id apitypes.LayerID, bounds []float64) (uint64, error) {
	if err := requireID(id, "layer_id"); err != nil {
		return 0, err
	}
	rect, err := Bounds(bounds)
	if err != nil {
		return 0, err
	}
	return s.ResizeLayer(id, rect)
}

func RaiseLayer(s *session.Session, id, relative apitypes.LayerID) (uint64, error) {
	if err := validateStackLayer(id, relative); err != nil {
		return 0, err
	}
	return s.RaiseLayer(id, relative)
}

func LowerLayer(s *session.Session, id, relative apitypes.LayerID) (uint64, error) {
	if err := validateStackLayer(id, relative); err != nil {
		return 0, err
	}
	return s.LowerLayer(id, relative)
}

func SetLayerState(s *session.Session, id apitypes.LayerID, state apitypes.LayerState, focus bool) (uint64, error) {
	if err := requireID(id, "layer_id"); err != nil {
		return 0, err
	}
	if state != "normal" && state != "minimized" || state == "minimized" && focus {
		return 0, validationErrorf("invalid layer state or focus")
	}
	return s.SetLayerState(id, state, focus)
}

func FloatBlock(s *session.Session, id apitypes.BlockID, bounds []float64) (apitypes.LayerID, uint64, error) {
	if err := requireID(id, "block_id"); err != nil {
		return apitypes.LayerID{}, 0, err
	}
	rect, err := Bounds(bounds)
	if err != nil {
		return apitypes.LayerID{}, 0, err
	}
	return s.FloatBlock(id, rect)
}

func ZoomBlock(s *session.Session, block apitypes.BlockID, window apitypes.WindowID, zoom *bool) (apitypes.BlockID, bool, uint64, error) {
	return s.SetBlockZoom(block, window, zoom)
}

func MoveBlock(s *session.Session, id, anchor apitypes.BlockID, direction, side string, ratio *float64) (session.MoveBlockResult, error) {
	if err := ValidateMoveBlock(id, anchor); err != nil {
		return session.MoveBlockResult{}, err
	}
	if direction == "" {
		direction = "horizontal"
	}
	if side == "" {
		side = "after"
	}
	dir, edge, err := validateSplit(direction, side)
	if err != nil {
		return session.MoveBlockResult{}, err
	}
	opts := []session.SplitOption{session.WithMoveBlockDirection(dir), session.WithMoveBlockSide(edge)}
	if ratio != nil {
		if !(*ratio > 0 && *ratio < 1) {
			return session.MoveBlockResult{}, validationErrorf("invalid ratio")
		}
		opts = append(opts, session.WithMoveBlockRatio(*ratio))
	}
	return s.MoveBlock(id, anchor, opts...)
}

type CloseWindowInput struct {
	WindowID apitypes.WindowID `json:"window_id"`
	Undoable bool              `json:"undoable"`
}

func (CloseWindowInput) Validate() error { return nil }

func CloseWindow(s *session.Session, in CloseWindowInput, hold func(apitypes.WindowID) (uint64, error)) (uint64, error) {
	if err := in.Validate(); err != nil {
		return 0, err
	}
	if in.WindowID.IsZero() {
		in.WindowID = s.FocusedPlace().WindowID
	}
	if hold != nil {
		return hold(in.WindowID)
	}
	return s.CloseWindow(in.WindowID)
}

func OwnBlock(s *session.Session, client string, blocks []apitypes.BlockID, mode string) ([]session.BlockOwner, error) {
	if client == "" {
		return nil, validationErrorf("client is not attached")
	}
	return s.OwnBlocks(client, blocks, mode)
}

func DisownBlock(s *session.Session, client string, blocks []apitypes.BlockID) ([]session.BlockOwner, error) {
	if client == "" {
		return nil, validationErrorf("client is not attached")
	}
	return s.DisownBlocks(client, blocks)
}
