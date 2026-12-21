package session

import (
	"iter"
	"sync"

	"github.com/rvabraham/spot/server/sdk/apitypes"
)

type sessionStagedPlacement struct {
	sess *Session
	ids  []apitypes.BlockID
	once sync.Once
}

func (p *sessionStagedPlacement) Commit()   { p.finish(true) }
func (p *sessionStagedPlacement) Rollback() { p.finish(false) }

func (p *sessionStagedPlacement) finish(commit bool) {
	p.sess.mu.Lock()
	defer p.sess.mu.Unlock()
	if commit {
		p.commitLocked()
	} else {
		p.once.Do(func() { p.finishLocked(false) })
	}
}

func (p *sessionStagedPlacement) commitLocked() {
	p.once.Do(func() { p.finishLocked(true) })
}

func (p *sessionStagedPlacement) finishLocked(commit bool) {
	for _, id := range p.ids {
		p.sess.releasePlacementHoldLocked(id, commit)
	}
}

// ? Reservations are made over fixture block IDs, not native SDK placement leases.
func (s *Session) StageSeq(ids iter.Seq[apitypes.BlockID]) (*sessionStagedPlacement, error) {
	return s.stageSeq(ids)
}

func (s *Session) stageSeq(ids iter.Seq[apitypes.BlockID]) (*sessionStagedPlacement, error) {
	p := &sessionStagedPlacement{sess: s}
	for id := range ids {
		if err := s.stageDetachedBlock(id); err != nil {
			p.Rollback()
			return nil, err
		}
		p.ids = append(p.ids, id)
	}
	return p, nil
}

func (s *Session) stageDetachedBlock(id apitypes.BlockID) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.state != 0 {
		return ErrSessionClosing
	}
	b := s.blocks[id]
	if b == nil || b.state != 0 {
		return ErrBlockNotFound
	}
	if b.placement != blockDetached {
		return ErrPlacementChanged
	}
	b.placement = blockPlacing
	return nil
}

func (s *Session) releasePlacementHoldLocked(id apitypes.BlockID, commit bool) {
	if b := s.blocks[id]; b != nil && b.placement == blockPlacing {
		b.placement = blockDetached
		if commit {
			if _, _, placed := s.blockPlacement(id); placed {
				b.placement = blockPlaced
			}
		}
		s.placementCond.Broadcast()
	}
}

// ? Fixture calls use the same admission gate as block API calls.
func (s *Session) RefSeq(ids iter.Seq[apitypes.BlockID]) ([]*Block, error) {
	blocks := make([]*Block, 0)
	for id := range ids {
		s.mu.Lock()
		block := s.blocks[id]
		ok := s.state == 0 && block != nil && s.enterCallLocked(block)
		s.mu.Unlock()
		if !ok {
			s.UnrefSeq(blocks)
			return nil, ErrBlockNotFound
		}
		blocks = append(blocks, block)
	}
	return blocks, nil
}

func (s *Session) UnrefSeq(blocks []*Block) {
	for _, b := range blocks {
		s.exitCall(b)
	}
}

func (s *Session) placeSeqLocked(ids iter.Seq[apitypes.BlockID]) {
	for id := range ids {
		s.releasePlacementHoldLocked(id, true)
	}
}
