package session

import (
	"context"
	"errors"
	"fmt"

	"github.com/rvabraham/spot/server/sdk/apitypes"
)

var ErrBlockUnavailable = errors.New("block unavailable")

type BlockUnavailableError struct {
	BlockID apitypes.BlockID
	Flavor  string
}

func (e *BlockUnavailableError) Error() string {
	return fmt.Sprintf("block %s cannot start: no loaded plugin offers flavor %q, which usually means its plugin failed to load", e.BlockID, e.Flavor)
}

func (e *BlockUnavailableError) Is(target error) bool { return target == ErrBlockUnavailable }

// ? Pending blocks in the fixture reserve an ID without exposing an unfinished implementation.
type PendingBlock struct {
	BlockID apitypes.BlockID
	session *Session
	record  BlockRecord
	factory BlockFactory
	done    chan struct{}
	cancel  context.CancelFunc
	block   *Block
	err     error
}

func (b *Block) Pending() *PendingBlock {
	s := b.session
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.pendingBlocks[b.id]
}

func (b *Block) neverStarts() bool {
	s := b.session
	s.mu.RLock()
	defer s.mu.RUnlock()
	return b.impl == nil && s.creators[b.creatorName] == nil
}

func (s *Session) registerPending(record BlockRecord, factory BlockFactory) (*PendingBlock, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.state != 0 {
		return nil, ErrSessionClosing
	}
	if s.blocks[record.BlockID] != nil || s.pendingBlocks[record.BlockID] != nil {
		return nil, validationErrorf("duplicate block %s", record.BlockID)
	}
	p := &PendingBlock{BlockID: record.BlockID, session: s, record: record, factory: factory, done: make(chan struct{})}
	s.pendingBlocks[p.BlockID] = p
	return p, nil
}

func (p *PendingBlock) Start(ctx context.Context) (*Block, error) {
	s := p.session
	s.mu.Lock()
	if s.pendingBlocks[p.BlockID] != p || p.cancel != nil {
		s.mu.Unlock()
		return p.wait(ctx)
	}
	ctx, cancel := context.WithCancel(ctx)
	p.cancel = cancel
	s.mu.Unlock()
	block, err := s.registerBlock(ctx, p.record, p.factory)
	cancel()
	s.mu.Lock()
	if s.pendingBlocks[p.BlockID] == p {
		p.block, p.err = block, err
		delete(s.pendingBlocks, p.BlockID)
		close(p.done)
	}
	s.mu.Unlock()
	return p.wait(context.Background())
}

func (p *PendingBlock) wait(ctx context.Context) (*Block, error) {
	select {
	case <-p.done:
		return p.block, p.err
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

func (s *Session) WaitBlockStarted(ctx context.Context, id apitypes.BlockID) (*Block, error) {
	s.mu.RLock()
	p, b := s.waitStartedLocked(id)
	s.mu.RUnlock()
	if p != nil {
		return p.wait(ctx)
	}
	if b == nil {
		return nil, ErrBlockNotFound
	}
	return b, nil
}

func (s *Session) waitStartedLocked(id apitypes.BlockID) (*PendingBlock, *Block) {
	return s.pendingBlocks[id], s.blocks[id]
}

func (s *Session) abortStartLocked(p *PendingBlock, err error) {
	if p.cancel != nil {
		p.cancel()
	}
	p.err = err
	delete(s.pendingBlocks, p.BlockID)
	close(p.done)
}
