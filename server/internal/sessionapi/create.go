package sessionapi

import (
	"context"
	"encoding/json"
	"errors"
	"strings"

	"github.com/rvabraham/spot/server/internal/session"
	"github.com/rvabraham/spot/server/sdk/apitypes"
)

type NewSplitInput struct {
	WindowID  apitypes.WindowID    `json:"window_id"`
	Anchor    SplitPlacementAnchor `json:"anchor_id"`
	Direction string               `json:"direction"`
	Side      string               `json:"side"`
	Ratio     *float64             `json:"ratio"`
	Layout    *LayoutSpec          `json:"layout"`
	Focus     bool                 `json:"focus"`
}

type SplitPlacementAnchor struct {
	block apitypes.BlockID
	split apitypes.SplitID
}

func (a *SplitPlacementAnchor) UnmarshalJSON(data []byte) error {
	var value string
	if err := json.Unmarshal(data, &value); err != nil {
		return err
	}
	*a = SplitPlacementAnchor{}
	if strings.HasPrefix(value, "split:") {
		return json.Unmarshal(data, &a.split)
	}
	return json.Unmarshal(data, &a.block)
}

func (a SplitPlacementAnchor) IsZero() bool { return a.block.IsZero() && a.split.IsZero() }

// This path handles a single new leaf.
func NewSplit(ctx context.Context, sess *session.Session, args NewSplitInput, owner string) (any, error) {
	if err := args.Validate(); err != nil {
		return nil, err
	}
	if args.Layout == nil || args.Layout.Block == nil || args.Layout.Split != nil {
		return nil, errors.New("bad_request: split requires a single block layout")
	}
	var inputRatio float64
	if args.Ratio != nil {
		inputRatio = *args.Ratio
	}
	direction, side, ratio, err := Split(args.Direction, args.Side, inputRatio)
	if err != nil {
		return nil, err
	}
	anchor := args.Anchor.block
	if args.Anchor.IsZero() {
		w := sess.FocusedWindow()
		if !args.WindowID.IsZero() {
			w = sess.Window(args.WindowID)
		}
		if w == nil {
			return nil, session.ErrWindowNotFound
		}
		var ok bool
		if anchor, ok = w.FocusedBlock(); !ok {
			return nil, session.ErrBlockNotFound
		}
	}
	options := []session.SplitOption{session.WithSplitDirection(direction), session.WithSplitSide(side), session.WithSplitRatio(ratio)}
	if args.Focus {
		options = append(options, session.WithSplitFocus())
	}
	var anchorID any = anchor
	if !args.Anchor.split.IsZero() {
		options = append(options, session.WithSplitAnchor(session.SplitAnchor(args.Anchor.split)))
		anchorID = args.Anchor.split
	}
	block, err := args.Layout.Block.Create(ctx, sess)
	if err != nil {
		return nil, err
	}
	if owner != "" {
		if _, err := sess.OwnBlocks(owner, []apitypes.BlockID{block.ID()}, "take"); err != nil {
			_, closeErr := sess.CloseBlockTiled(block.ID())
			return nil, errors.Join(err, closeErr)
		}
	}
	split, rev, err := sess.SplitBlock(anchor, block.ID(), options...)
	if err != nil {
		_, closeErr := sess.CloseBlockTiled(block.ID())
		return nil, errors.Join(err, closeErr)
	}
	return struct {
		Revision uint64             `json:"revision"`
		Anchor   any                `json:"anchor_id"`
		Blocks   []apitypes.BlockID `json:"block_ids"`
		Splits   []apitypes.SplitID `json:"split_ids"`
	}{rev, anchorID, []apitypes.BlockID{block.ID()}, []apitypes.SplitID{split}}, nil
}

type BlockSpec struct {
	Flavor  string          `json:"flavor"`
	Label   apitypes.Label  `json:"label"`
	Host    string          `json:"host"`
	Options json.RawMessage `json:"options"`
}

type remoteBlockKey struct{}

func WithRemoteBlockCreator(ctx context.Context, create func(context.Context, *session.Session, BlockSpec) (*session.Block, error)) context.Context {
	return context.WithValue(ctx, remoteBlockKey{}, create)
}

func (b BlockSpec) Create(ctx context.Context, sess *session.Session) (*session.Block, error) {
	if err := ValidateNewBlock(session.BlockCreateReq{Flavor: b.Flavor, Label: b.Label, Options: b.Options}); err != nil {
		return nil, err
	}
	if b.Host != "" {
		if create, ok := ctx.Value(remoteBlockKey{}).(func(context.Context, *session.Session, BlockSpec) (*session.Block, error)); ok {
			return create(ctx, sess, b)
		}
		return nil, errors.New("the host has not been reached")
	}
	options := []session.BlockOption{session.WithBlockLabel(b.Label)}
	if b.Options != nil {
		options = append(options, session.WithBlockOptions(b.Options))
	}
	return sess.NewBlock(ctx, b.Flavor, options...)
}

type WindowSpec struct {
	Label  apitypes.Label `json:"window_label"`
	Focus  *bool          `json:"focus"`
	Layout *LayoutSpec    `json:"layout"`
}

type LayoutSpec struct {
	Block *BlockSpec `json:"block"`
	Split *struct {
		Direction string      `json:"direction"`
		Ratio     *float64    `json:"ratio"`
		Before    *LayoutSpec `json:"before"`
		After     *LayoutSpec `json:"after"`
	} `json:"split"`
}

type NewWindowResult struct {
	Revision uint64             `json:"revision"`
	WindowID apitypes.WindowID  `json:"window_id"`
	BlockIDs []apitypes.BlockID `json:"block_ids"`
}

type NewLayerResult struct {
	Revision uint64             `json:"revision"`
	LayerID  apitypes.LayerID   `json:"layer_id"`
	Blocks   []apitypes.BlockID `json:"block_ids"`
}

type NewLayerInput struct {
	WindowID apitypes.WindowID `json:"window_id"`
	Bounds   []float64         `json:"bounds"`
	Layout   *LayoutSpec       `json:"layout"`
	Focus    bool              `json:"focus"`
}

func (in NewLayerInput) Validate() error {
	if _, err := Bounds(in.Bounds); err != nil {
		return err
	}
	return in.Layout.Validate()
}

func NewLayer(ctx context.Context, sess *session.Session, window apitypes.WindowID, bounds []float64, tree *LayoutSpec, focus bool) (NewLayerResult, error) {
	if err := (NewLayerInput{window, bounds, tree, focus}).Validate(); err != nil {
		return NewLayerResult{}, err
	}
	rect, _ := Bounds(bounds)
	var ids []apitypes.BlockID
	root, err := tree.create(ctx, sess, &ids)
	var id apitypes.LayerID
	var rev uint64
	if err == nil {
		id, rev, err = sess.NewLayer(window, rect, root, focus)
	}
	if err != nil {
		for _, id := range ids {
			_, _ = sess.CloseBlockTiled(id)
		}
		return NewLayerResult{}, err
	}
	return NewLayerResult{rev, id, ids}, nil
}

func NewWindow(ctx context.Context, sess *session.Session, args WindowSpec) (NewWindowResult, error) {
	if err := args.Validate(); err != nil {
		return NewWindowResult{}, err
	}
	ids := make([]apitypes.BlockID, 0)
	root, err := args.Layout.create(ctx, sess, &ids)
	var w *session.Window
	var rev uint64
	if err == nil {
		w, rev, err = sess.NewWindowLayout(root, session.WithLabel(args.Label), session.WithWindowFocus(args.Focus == nil || *args.Focus))
	}
	if err != nil {
		for _, id := range ids {
			_, closeErr := sess.CloseBlockTiled(id)
			err = errors.Join(err, closeErr)
		}
		return NewWindowResult{}, err
	}
	return NewWindowResult{rev, w.ID(), ids}, nil
}

func (in NewSplitInput) Validate() error {
	if !in.Anchor.IsZero() && !in.WindowID.IsZero() {
		return validationErrorf("anchor_id and window_id are mutually exclusive")
	}
	var ratio float64
	if in.Ratio != nil {
		ratio = *in.Ratio
	}
	if _, _, _, err := Split(in.Direction, in.Side, ratio); err != nil {
		return err
	}
	return in.Layout.Validate()
}

func (in WindowSpec) Validate() error {
	if err := in.Layout.Validate(); err != nil {
		return err
	}
	return ValidateWindowLabel(in.Label)
}

func (node *LayoutSpec) Validate() error {
	n := 0
	return node.validate(0, &n)
}

func (node *LayoutSpec) validate(depth int, leaves *int) error {
	if node == nil || depth > 128 || *leaves >= 1024 || (node.Block == nil) == (node.Split == nil) {
		return validationErrorf("invalid layout node")
	}
	if node.Block != nil {
		*leaves = *leaves + 1
		return ValidateNewBlock(session.BlockCreateReq{Flavor: node.Block.Flavor, Label: node.Block.Label, Options: node.Block.Options})
	}
	s := node.Split
	var ratio float64
	if s.Ratio != nil {
		ratio = *s.Ratio
	}
	if _, _, _, err := Split(s.Direction, "before", ratio); err != nil {
		return err
	}
	if err := s.Before.validate(depth+1, leaves); err != nil {
		return err
	}
	return s.After.validate(depth+1, leaves)
}

func (node *LayoutSpec) create(ctx context.Context, sess *session.Session, ids *[]apitypes.BlockID) (*session.NodeRecord, error) {
	if node.Block != nil {
		block, err := node.Block.Create(ctx, sess)
		if err != nil {
			return nil, err
		}
		*ids = append(*ids, block.ID())
		return &session.NodeRecord{BlockID: block.ID()}, nil
	}
	s := node.Split
	var inputRatio float64
	if s.Ratio != nil {
		inputRatio = *s.Ratio
	}
	_, _, ratio, err := Split(s.Direction, "before", inputRatio)
	if err != nil {
		return nil, err
	}
	a, err := s.Before.create(ctx, sess, ids)
	if err != nil {
		return nil, err
	}
	b, err := s.After.create(ctx, sess, ids)
	if err != nil {
		return nil, err
	}
	return &session.NodeRecord{Split: &session.SplitRecord{Direction: s.Direction, Ratio: ratio, Before: a, After: b}}, nil
}
