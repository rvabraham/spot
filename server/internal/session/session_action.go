package session

import (
	"context"

	"github.com/rvabraham/spot/server/sdk/apitypes"
)

// ? Clean dispatch adapter; Spot's action interfaces and ticket delivery are not yet modeled.
type Action func(context.Context, *Session, *Block) (any, error)

type actionResult struct {
	value any
	err   error
}

type sessionAction struct {
	blockID apitypes.BlockID
	action  Action
	done    chan actionResult
	ctx     context.Context
}

type actionConfig struct {
	wait context.Context
}

type ActionOption func(*actionConfig)

func WithWaitContext(ctx context.Context) ActionOption {
	return func(c *actionConfig) { c.wait = ctx }
}

func (s *Session) Action(ctx context.Context, id apitypes.BlockID, action Action, options ...ActionOption) (any, error) {
	if action == nil {
		return nil, validationErrorf("action is required")
	}
	config := actionConfig{wait: ctx}
	for _, option := range options {
		if option != nil {
			option(&config)
		}
	}
	if config.wait == nil {
		config.wait = ctx
	}
	req := sessionAction{blockID: id, action: action, done: make(chan actionResult, 1), ctx: ctx}
	select {
	case s.actionCh <- req:
	case <-s.ctx.Done():
		return nil, s.wrapClosing(ctx.Err())
	case <-ctx.Done():
		return nil, ctx.Err()
	case <-config.wait.Done():
		return nil, config.wait.Err()
	}
	select {
	case result := <-req.done:
		return result.value, result.err
	case <-s.ctx.Done():
		return nil, ErrSessionClosing
	case <-ctx.Done():
		return nil, ctx.Err()
	case <-config.wait.Done():
		return nil, config.wait.Err()
	}
}

func (s *Session) processAction(req sessionAction) {
	ctx, cancel := context.WithCancel(req.ctx)
	stop := context.AfterFunc(s.ctx, cancel)
	defer stop()
	defer cancel()
	var result actionResult
	switch {
	case ctx.Err() != nil:
		result.err = ctx.Err()
	case req.blockID.IsZero():
		result.value, result.err = req.action(ctx, s, nil)
	default:
		result.err = s.withBlockOrQueue(ctx, req.blockID, func(block *Block) error {
			result.value, result.err = req.action(ctx, s, block)
			return result.err
		})
	}
	req.done <- result
}

func (s *Session) wrapClosing(err error) error {
	if err != nil {
		return err
	}
	return ErrSessionClosing
}

func (s *Session) CheckpointBlock(ctx context.Context, id apitypes.BlockID) error {
	if id.IsZero() {
		return ErrBlockNotFound
	}
	_, err := s.Action(ctx, apitypes.BlockID{}, func(_ context.Context, _ *Session, _ *Block) (any, error) {
		block, found := s.Block(id)
		if !found {
			return nil, ErrBlockNotFound
		}
		if s.blockCheckpoint != nil {
			s.blockCheckpoint(block)
		}
		return nil, nil
	})
	return err
}

func (s *Session) syncActions(ctx context.Context) error {
	_, err := s.Action(ctx, apitypes.BlockID{}, func(context.Context, *Session, *Block) (any, error) {
		return nil, nil
	})
	return err
}
