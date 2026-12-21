package session

import (
	"context"
	"fmt"

	"github.com/rvabraham/spot/server/internal/layout"
	"github.com/rvabraham/spot/server/sdk/apitypes"
)

type LayoutReq struct {
	Block *BlockCreateReq
	Split *LayoutSplitReq
}

// ? The fixture builds detached blocks first, then publishes their tiled window.
func (s *Session) NewBlockTiled(ctx context.Context, req *LayoutReq, options ...WindowOption) (*Window, uint64, error) {
	if err := req.Validate(); err != nil {
		return nil, 0, err
	}
	var ids []apitypes.BlockID
	root, err := blockLayout(req, func(req *BlockCreateReq) (apitypes.BlockID, error) {
		block, err := s.NewBlock(ctx, req.Flavor, WithBlockLabel(req.Label), WithBlockOptions(req.Options))
		if err != nil {
			return apitypes.BlockID{}, err
		}
		ids = append(ids, block.id)
		return block.id, nil
	})
	if err == nil {
		window, revision, placeErr := s.NewWindowLayout(root, options...)
		if placeErr == nil {
			return window, revision, nil
		}
		err = placeErr
	}
	_ = s.closeBlocks(ids)
	return nil, 0, err
}

func blockLayout(req *LayoutReq, create func(*BlockCreateReq) (apitypes.BlockID, error)) (*NodeRecord, error) {
	if req.Block != nil {
		id, err := create(req.Block)
		if err != nil {
			return nil, err
		}
		return &NodeRecord{BlockID: id}, nil
	}
	split := req.Split
	before, err := blockLayout(split.Before, create)
	if err != nil {
		return nil, err
	}
	after, err := blockLayout(split.After, create)
	if err != nil {
		return nil, err
	}
	return &NodeRecord{Split: &SplitRecord{Direction: split.Direction.String(), Ratio: split.Ratio, Before: before, After: after}}, nil
}

func (s *Session) CloseBlockTiled(id apitypes.BlockID) (uint64, error) {
	_, revision, err := s.ClosePane(id, apitypes.WindowID{}, false)
	return revision, err
}

type LayoutSplitReq struct {
	Direction layout.SplitDirection
	Ratio     float64
	Before    *LayoutReq
	After     *LayoutReq
}

func (req *LayoutReq) Validate() error {
	if req == nil {
		return validationErrorf("layout is required")
	}
	if (req.Block == nil) == (req.Split == nil) {
		return validationErrorf("layout must contain exactly one of block or split")
	}
	if req.Block != nil {
		return asValidationError(req.Block.Validate())
	}
	return asValidationError(req.Split.Validate())
}

func (req *LayoutSplitReq) Validate() error {
	if req == nil {
		return validationErrorf("layout split is required")
	}
	if req.Direction != layout.Horizontal && req.Direction != layout.Vertical {
		return validationErrorf("invalid split direction %q", req.Direction)
	}
	if _, err := normalizedSplitRatio(req.Ratio); err != nil {
		return err
	}
	if req.Before == nil {
		return validationErrorf("layout split before child is required")
	}
	if req.After == nil {
		return validationErrorf("layout split after child is required")
	}
	if err := req.Before.Validate(); err != nil {
		return asValidationError(fmt.Errorf("layout split before: %w", err))
	}
	if err := req.After.Validate(); err != nil {
		return asValidationError(fmt.Errorf("layout split after: %w", err))
	}
	return nil
}
