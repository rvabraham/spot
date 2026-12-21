package session

import (
	"errors"
	"fmt"

	"github.com/rvabraham/spot/server/sdk/apitypes"
)

// ? Sentinel names inferred from their messages and identity checks.
var (
	ErrPlacementChanged = errors.New("block placement changed")
	ErrBlockNotFound    = errors.New("block not found")
	ErrBlockDetached    = errors.New("block is detached")
	ErrBlockPlacing     = errors.New("block placement in progress")
)

type placementChangedError struct {
	err error
}

func (e *placementChangedError) Error() string { return e.err.Error() }
func (e *placementChangedError) Unwrap() error { return e.err }
func (e *placementChangedError) Is(target error) bool {
	return target == ErrPlacementChanged
}

func placementChangedf(format string, args ...any) error {
	return &placementChangedError{err: fmt.Errorf(format, args...)}
}

type BlockPlacementError struct {
	BlockID apitypes.BlockID
	Count   int
}

func (e *BlockPlacementError) Error() string {
	if e == nil {
		return "invalid block placement"
	}
	if e.Count == 0 {
		return fmt.Sprintf("block %s not found in any window", e.BlockID)
	}
	return fmt.Sprintf("block %s has %d window placements", e.BlockID, e.Count)
}

func (e *BlockPlacementError) Unwrap() error {
	if e == nil || e.Count != 0 {
		return nil
	}
	return ErrBlockNotFound
}

func (s *Session) detachBlockState(id apitypes.BlockID) (uint64, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	err := s.detachBlockStateErrLocked(id)
	return s.viewRevision, err
}

func (s *Session) detachBlockStateErrLocked(id apitypes.BlockID) error {
	if block := s.blocks[id]; block != nil {
		return block.detachPlacementErrLocked()
	}
	return fmt.Errorf("%w: %s", ErrBlockNotFound, id)
}

func (s *Session) detachBlockRaceResult(id apitypes.BlockID, original error) (uint64, error) {
	revision, err := s.detachBlockState(id)
	if errors.Is(err, ErrBlockDetached) {
		return revision, nil
	}
	if err == nil {
		return 0, original
	}
	return 0, err
}
