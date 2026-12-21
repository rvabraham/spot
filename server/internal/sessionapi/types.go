package sessionapi

import (
	"errors"
	"fmt"

	"github.com/rvabraham/spot/server/internal/layout"
	"github.com/rvabraham/spot/server/internal/netapi"
	"github.com/rvabraham/spot/server/internal/session"
	"github.com/rvabraham/spot/server/sdk/apitypes"
)

func validationErrorf(format string, args ...any) error {
	return &netapi.InvalidRequestError{Err: fmt.Errorf(format, args...)}
}

func asValidationError(err error) error {
	var invalid *netapi.InvalidRequestError
	if err == nil || errors.As(err, &invalid) {
		return err
	}
	return &netapi.InvalidRequestError{Err: err}
}

func Bounds(values []float64) (layout.FloatingRect, error) {
	if len(values) != 4 {
		return layout.FloatingRect{}, validationErrorf("bounds must have four coordinates")
	}
	rect := layout.FloatingRect{X: values[0], Y: values[1], W: values[2], H: values[3]}
	if err := validateBounds(rect); err != nil {
		return layout.FloatingRect{}, err
	}
	return rect, nil
}

func validateBounds(rect layout.FloatingRect) error {
	if !rect.Valid() {
		return validationErrorf("invalid floating bounds")
	}
	return nil
}

func Split(direction, side string, ratio float64) (layout.SplitDirection, layout.Side, float64, error) {
	dir, edge, err := validateSplit(direction, side)
	if err != nil {
		return 0, 0, 0, err
	}
	if err := validateSplitRatio(ratio); err != nil {
		return 0, 0, 0, err
	}
	if ratio == 0 {
		ratio = .5
	}
	return dir, edge, ratio, nil
}

func validateSplit(direction, side string) (layout.SplitDirection, layout.Side, error) {
	var dir layout.SplitDirection
	switch direction {
	case "horizontal":
		dir = layout.Horizontal
	case "vertical":
		dir = layout.Vertical
	default:
		return 0, 0, validationErrorf("invalid direction")
	}
	switch side {
	case "before":
		return dir, layout.Before, nil
	case "after":
		return dir, layout.After, nil
	default:
		return 0, 0, validationErrorf("invalid side")
	}
}

func validateSplitRatio(ratio float64) error {
	if ratio != 0 && !(ratio > 0 && ratio < 1) {
		return validationErrorf("invalid ratio")
	}
	return nil
}

func validateStackLayer(id, relative apitypes.LayerID) error {
	if id.IsZero() {
		return validationErrorf("layer_id is required")
	}
	if id == relative {
		return validationErrorf("relative_layer_id must differ from layer_id")
	}
	return nil
}

type FocusDirectionInput struct{ Direction string }

func (in FocusDirectionInput) Validate() error {
	switch in.Direction {
	case "left", "right", "up", "down":
		return nil
	default:
		return validationErrorf("invalid direction")
	}
}

type ResizePaneInput struct {
	Before, After apitypes.BlockID
	Direction     string
	Ratio         float64
}

func (in ResizePaneInput) Validate() error {
	if in.Before.IsZero() || in.After.IsZero() || in.Before == in.After {
		return validationErrorf("distinct before_block_id and after_block_id are required")
	}
	if in.Direction != "horizontal" && in.Direction != "vertical" {
		return validationErrorf("invalid direction")
	}
	if !(in.Ratio > 0 && in.Ratio < 1) {
		return validationErrorf("invalid ratio")
	}
	return nil
}

func requireID[T interface{ IsZero() bool }](id T, name string) error {
	if id.IsZero() {
		return validationErrorf("%s is required", name)
	}
	return nil
}

func validatePair[T comparableElement](id, other T, name, otherName string) error {
	if err := requireID(id, name); err != nil {
		return err
	}
	if err := requireID(other, otherName); err != nil {
		return err
	}
	if id == other {
		return validationErrorf("%s must differ from %s", otherName, name)
	}
	return nil
}

type comparableElement interface {
	comparable
	IsZero() bool
}

func ValidateMoveBlock(id, anchor apitypes.BlockID) error {
	return validatePair(id, anchor, "block_id", "anchor_block_id")
}

func ValidateNewBlock(req session.BlockCreateReq) error {
	return asValidationError(req.Validate())
}

func ValidateWindowLabel(label apitypes.Label) error {
	_, err := apitypes.NormalizeLabel(label)
	return asValidationError(err)
}
