package server

import (
	"context"
	"errors"
	"fmt"

	"github.com/rvabraham/spot/server/internal/session"
	"github.com/rvabraham/spot/server/sdk/apitypes"
)

type TransferWindowInput struct {
	SessionID      apitypes.SessionID `json:"session_id"`
	WindowID       apitypes.WindowID  `json:"window_id"`
	ToSessionID    apitypes.SessionID `json:"to_session_id"`
	BeforeWindowID *apitypes.WindowID `json:"before_window_id"`
	Focus          *bool              `json:"focus"`
}

type TransferWindowOutput struct {
	Revision   uint64 `json:"revision"`
	ToRevision uint64 `json:"to_revision"`
}

func (s *Sessions) transferWindow(ctx context.Context, in TransferWindowInput) (TransferWindowOutput, error) {
	return s.TransferWindow(ctx, in)
}

// ? The clean session transfers saved block records rather than rebinding live SDK handles.
func (s *Sessions) TransferWindow(ctx context.Context, in TransferWindowInput) (TransferWindowOutput, error) {
	return TransferWindow(ctx, in, s.Lookup)
}

func TransferWindow(ctx context.Context, in TransferWindowInput, lookup func(apitypes.SessionID) (*session.Session, bool)) (TransferWindowOutput, error) {
	if in.SessionID.IsZero() || in.WindowID.IsZero() || in.ToSessionID.IsZero() {
		return TransferWindowOutput{}, errors.New("bad_request: session_id, window_id, and to_session_id are required")
	}
	if in.SessionID == in.ToSessionID {
		return TransferWindowOutput{}, errors.New("bad_request: destination must be a different session")
	}
	src, ok := lookup(in.SessionID)
	if !ok {
		return TransferWindowOutput{}, &SessionNotFoundError{SessionID: in.SessionID}
	}
	dst, ok := lookup(in.ToSessionID)
	if !ok {
		return TransferWindowOutput{}, &SessionNotFoundError{SessionID: in.ToSessionID}
	}
	window := src.Window(in.WindowID)
	if window == nil {
		return TransferWindowOutput{}, &session.WindowNotFoundError{WindowID: in.WindowID}
	}
	var before apitypes.WindowID
	if in.BeforeWindowID != nil {
		before = *in.BeforeWindowID
	}
	if err := dst.CheckWindowLanding(window.PaneCount(), before); err != nil {
		return TransferWindowOutput{}, err
	}
	if err := ctx.Err(); err != nil {
		return TransferWindowOutput{}, err
	}
	transfer, err := src.ReleaseWindow(in.WindowID)
	if err != nil {
		return TransferWindowOutput{}, err
	}
	focus := in.Focus != nil && *in.Focus
	if _, err := dst.AdoptWindowAt(ctx, transfer, before, focus); err != nil {
		if _, rollbackErr := src.ReturnWindow(context.WithoutCancel(ctx), transfer); rollbackErr != nil {
			transfer.Close()
			return TransferWindowOutput{}, errors.Join(err, fmt.Errorf("return transferred window: %w", rollbackErr))
		}
		return TransferWindowOutput{}, err
	}
	return TransferWindowOutput{Revision: src.View().ViewRevision, ToRevision: dst.View().ViewRevision}, nil
}
