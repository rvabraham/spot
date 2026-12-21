package http

import (
	"context"
	"errors"

	"github.com/rvabraham/spot/server/internal/session"
	"github.com/rvabraham/spot/server/internal/sessionapi"
	"github.com/rvabraham/spot/server/sdk/apitypes"
)

func (s *SessionControl) addPlacementMethods(methods map[string]Method) {
	s.addLayerMethods(methods)
	methods["session.move_block"] = inSession(s, func(_ context.Context, sess *session.Session, args struct {
		blockTarget
		Anchor    apitypes.BlockID `json:"anchor_block_id"`
		Direction string           `json:"direction"`
		Side      string           `json:"side"`
		Ratio     *float64         `json:"ratio"`
	}) (any, error) {
		return sessionapi.MoveBlock(sess, args.BlockID, args.Anchor, args.Direction, args.Side, args.Ratio)
	})
	methods["session.focus_direction"] = revision(s, func(sess *session.Session, args struct {
		relativeTarget
		Direction string `json:"direction"`
	}) (uint64, error) {
		return sessionapi.FocusDirection(sess, args.Direction, args.Wrap)
	})
	methods["session.resize_pane"] = revision(s, func(sess *session.Session, args struct {
		sessionTarget
		Direction string           `json:"direction"`
		Before    apitypes.BlockID `json:"before_block_id"`
		After     apitypes.BlockID `json:"after_block_id"`
		Ratio     float64          `json:"ratio"`
	}) (uint64, error) {
		return sessionapi.ResizePane(sess, args.Before, args.After, args.Direction, args.Ratio)
	})
	methods["block.close"] = inSession(s, func(ctx context.Context, sess *session.Session, args struct {
		blockTarget
		WindowID apitypes.WindowID `json:"window_id"`
		KeepLast bool              `json:"keep_last"`
		closeUndoOptions
	}) (any, error) {
		if args.BlockID.IsZero() == args.WindowID.IsZero() {
			return nil, errors.New("bad_request: select exactly one block or window")
		}
		ttl := args.duration()
		if scope := closeUndoOwner(ctx, sess, args.Undoable && ttl > 0); scope != nil {
			id, rev, err := holdClose(scope, sess, args.BlockID, args.WindowID, args.KeepLast, false, ttl)
			return struct {
				revisionResult
				BlockID apitypes.BlockID `json:"block_id"`
			}{revisionResult{rev}, id}, err
		}
		id, rev, err := sess.ClosePane(args.BlockID, args.WindowID, args.KeepLast)
		return struct {
			revisionResult
			BlockID apitypes.BlockID `json:"block_id"`
		}{revisionResult{rev}, id}, err
	})
}

type layerTarget struct {
	sessionTarget
	LayerID apitypes.LayerID `json:"layer_id"`
}

func (s *SessionControl) addLayerMethods(methods map[string]Method) {
	methods["session.close_layer"] = revision(s, func(sess *session.Session, args layerTarget) (uint64, error) {
		return sessionapi.CloseLayer(sess, args.LayerID)
	})
	methods["session.resize_layer"] = revision(s, func(sess *session.Session, args struct {
		layerTarget
		Bounds []float64 `json:"bounds"`
	}) (uint64, error) {
		return sessionapi.ResizeLayer(sess, args.LayerID, args.Bounds)
	})
	type relativeLayer struct {
		layerTarget
		Relative apitypes.LayerID `json:"relative_layer_id"`
	}
	methods["session.raise_layer"] = revision(s, func(sess *session.Session, args relativeLayer) (uint64, error) {
		return sessionapi.RaiseLayer(sess, args.LayerID, args.Relative)
	})
	methods["session.lower_layer"] = revision(s, func(sess *session.Session, args relativeLayer) (uint64, error) {
		return sessionapi.LowerLayer(sess, args.LayerID, args.Relative)
	})
	methods["session.set_layer_state"] = revision(s, func(sess *session.Session, args struct {
		layerTarget
		State apitypes.LayerState `json:"state"`
		Focus bool                `json:"focus"`
	}) (uint64, error) {
		return sessionapi.SetLayerState(sess, args.LayerID, args.State, args.Focus)
	})
	type result struct {
		revisionResult
		LayerID apitypes.LayerID `json:"layer_id"`
	}
	methods["session.float_block"] = inSession(s, func(_ context.Context, sess *session.Session, args struct {
		blockTarget
		Bounds []float64 `json:"bounds"`
	}) (any, error) {
		id, rev, err := sessionapi.FloatBlock(sess, args.BlockID, args.Bounds)
		return result{revisionResult{rev}, id}, err
	})
	methods["session.new_layer"] = inSessionWithRemoteBlocks(s, func(ctx context.Context, sess *session.Session, args struct {
		windowTarget
		Bounds []float64              `json:"bounds"`
		Layout *sessionapi.LayoutSpec `json:"layout"`
		Focus  bool                   `json:"focus"`
	}) (any, error) {
		return sessionapi.NewLayer(ctx, sess, args.WindowID, args.Bounds, args.Layout, args.Focus)
	})
}
