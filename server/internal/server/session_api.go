package server

import (
	"context"
	"errors"

	"github.com/rvabraham/spot/server/internal/session"
	"github.com/rvabraham/spot/server/sdk/apitypes"
)

type CreateSessionInput struct {
	Label          apitypes.Label              `json:"label"`
	InitialWindows []SessionInitialWindowInput `json:"initial_windows"`
	IdempotencyKey string                      `json:"idempotency_key"`
}

type SessionInitialWindowInput struct {
	WindowLabel apitypes.Label     `json:"window_label"`
	Layout      *session.LayoutReq `json:"layout"`
}

type CreateSessionOutput struct {
	SessionID      apitypes.SessionID     `json:"session_id"`
	InitialWindows []SessionInitialWindow `json:"initial_windows,omitempty"`
}

type SessionInitialWindow struct {
	WindowID apitypes.WindowID  `json:"window_id"`
	BlockIDs []apitypes.BlockID `json:"block_ids"`
	Revision uint64             `json:"revision"`
}

type ListSessionsInput struct{}
type ListSessionsOutput struct {
	Sessions []ListedSession `json:"sessions"`
}

type MoveSessionInput struct {
	SessionID       apitypes.SessionID  `json:"session_id"`
	BeforeSessionID *apitypes.SessionID `json:"before_session_id"`
}

type DestroySessionInput struct {
	SessionID apitypes.SessionID `json:"session_id"`
	Undoable  bool               `json:"undoable"`
}

type MoveSessionOutput struct{}
type DestroySessionOutput struct{}

func (s *Sessions) Register(router *Router) {
	create := &idempotentHandler{method: "session.create", next: typedHandler(s.createSession), cache: &s.retries}
	router.methods["session.create"] = apiMethod{handler: create.ServeAPI, describe: create.MethodDesc}
	router.methods["session.list"] = apiMethod{handler: typedHandler(s.list)}
	router.methods["session.move"] = apiMethod{handler: typedHandler(s.move)}
	router.methods["session.destroy"] = apiMethod{handler: typedHandler(s.destroySession), ordered: true}
	router.methods["session.transfer_window"] = apiMethod{handler: typedHandler(s.transferWindow), ordered: true}
	registerSessionMethod(router, s, "session.set_label", func(_ context.Context, sess *session.Session, in setSessionLabelInput) (uint64, error) {
		return sess.SetLabel(in.Label)
	})
	registerSessionMethod(router, s, "session.close_window", func(ctx context.Context, sess *session.Session, in closeSessionWindowInput) (uint64, error) {
		if in.WindowID.IsZero() {
			in.WindowID = sess.View().ActiveWindowID
			if in.WindowID.IsZero() {
				return 0, actionErrorf("conflict", "no active window")
			}
		}
		stream := closeUndoFor(ctx, sess.ID(), in.Undoable)
		if stream == nil {
			return sess.CloseWindow(in.WindowID)
		}
		held, err := sess.ReleaseWindow(in.WindowID)
		if err != nil {
			return 0, err
		}
		stream.server.closeUndo.add(stream, undoCloseEntry{
			release: held.Close,
			restore: func(ctx context.Context) (undoCloseOutput, error) {
				window, err := sess.ReturnWindow(ctx, held)
				if err != nil {
					return undoCloseOutput{}, err
				}
				return undoCloseOutput{SessionID: sess.ID(), WindowID: window.ID()}, nil
			},
		})
		return sess.View().ViewRevision, nil
	})
}

// ? The clean session supplies ID-based default labels.
func (s *Sessions) createSession(ctx context.Context, in CreateSessionInput) (CreateSessionOutput, error) {
	for _, initial := range in.InitialWindows {
		if err := initial.Layout.Validate(); err != nil {
			return CreateSessionOutput{}, err
		}
		if _, err := apitypes.NormalizeLabel(initial.WindowLabel); err != nil {
			return CreateSessionOutput{}, err
		}
	}
	var output CreateSessionOutput
	sess, err := s.createInitialized(func(sess *session.Session) error {
		for _, initial := range in.InitialWindows {
			if err := ctx.Err(); err != nil {
				return err
			}
			window, revision, err := sess.NewBlockTiled(ctx, initial.Layout, session.WithLabel(initial.WindowLabel))
			if err != nil {
				return err
			}
			for _, record := range sess.View().Windows {
				if record.WindowID == window.ID() {
					output.InitialWindows = append(output.InitialWindows, SessionInitialWindow{
						WindowID: window.ID(), BlockIDs: tiledBlockIDs(nil, record.Tiled.Root), Revision: revision,
					})
					break
				}
			}
		}
		return ctx.Err()
	}, session.WithSessionLabel(in.Label))
	if err != nil {
		return CreateSessionOutput{}, err
	}
	output.SessionID = sess.ID()
	return output, nil
}

func tiledBlockIDs(ids []apitypes.BlockID, root *session.NodeRecord) []apitypes.BlockID {
	if root == nil {
		return ids
	}
	if root.Split == nil {
		return append(ids, root.BlockID)
	}
	return tiledBlockIDs(tiledBlockIDs(ids, root.Split.Before), root.Split.After)
}

func (s *Sessions) list(_ context.Context, _ ListSessionsInput) (ListSessionsOutput, error) {
	return ListSessionsOutput{Sessions: s.snapshot()}, nil
}

func (s *Sessions) move(_ context.Context, in MoveSessionInput) (MoveSessionOutput, error) {
	if in.SessionID.IsZero() || in.BeforeSessionID != nil && *in.BeforeSessionID == in.SessionID {
		return MoveSessionOutput{}, errors.New("bad_request: invalid session move")
	}
	return MoveSessionOutput{}, s.Move(in.SessionID, in.BeforeSessionID)
}

func (s *Sessions) destroySession(ctx context.Context, in DestroySessionInput) (DestroySessionOutput, error) {
	if in.SessionID.IsZero() {
		return DestroySessionOutput{}, errors.New("bad_request: session_id is required")
	}
	if stream := closeUndoFor(ctx, in.SessionID, in.Undoable); stream != nil {
		if restore, release, ok := s.hold(in.SessionID); ok {
			stream.server.closeUndo.add(stream, undoCloseEntry{
				restore: func(context.Context) (undoCloseOutput, error) {
					if err := restore(); err != nil {
						return undoCloseOutput{}, err
					}
					sess, ok := s.Lookup(in.SessionID)
					if !ok {
						return undoCloseOutput{}, &SessionNotFoundError{SessionID: in.SessionID}
					}
					place := sess.FocusedPlace()
					return undoCloseOutput{in.SessionID, place.WindowID, place.BlockID}, nil
				},
				release: release,
			})
			return DestroySessionOutput{}, nil
		}
	}
	return DestroySessionOutput{}, s.destroy(in.SessionID, false)
}
