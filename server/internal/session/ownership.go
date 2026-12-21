package session

import (
	"slices"
	"strings"

	"github.com/rvabraham/spot/server/sdk/apitypes"
)

type blockClaim struct {
	client string
	take   bool
}

type BlockOwner struct {
	BlockID apitypes.BlockID `json:"block_id"`
	Owner   *string          `json:"owner"`
}

func (b *Block) Owner() string {
	b.session.mu.RLock()
	defer b.session.mu.RUnlock()
	return b.owner
}

func (s *Session) OwnBlocks(client string, ids []apitypes.BlockID, mode string) ([]BlockOwner, error) {
	if mode != "" && mode != "take" && mode != "request" {
		return nil, validationErrorf("invalid ownership mode")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	blocks, err := s.ownerTargetsLocked(client, ids)
	if err != nil {
		return nil, err
	}
	var changed []*Block
	out := make([]BlockOwner, 0, len(blocks))
	for _, b := range blocks {
		b.claims = slices.DeleteFunc(b.claims, func(c blockClaim) bool { return c.client == client })
		take := mode != "request"
		b.claims = append(b.claims, blockClaim{client, take})
		if b.owner != client && (take || b.owner == "") {
			s.claimCreatedBlock(b, client)
			changed = append(changed, b)
		}
		out = append(out, blockOwner(b))
	}
	s.emitOwnerChangesLocked(changed)
	return out, nil
}

func (s *Session) claimCreatedBlock(block *Block, client string) {
	block.owner = client
}

func (s *Session) DisownBlocks(client string, ids []apitypes.BlockID) ([]BlockOwner, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	blocks, err := s.ownerTargetsLocked(client, ids)
	if err != nil {
		return nil, err
	}
	return s.disownBlocksLocked(client, blocks), nil
}

func (s *Session) disownBlocksLocked(client string, blocks []*Block) []BlockOwner {
	out := make([]BlockOwner, 0, len(blocks))
	var changed []*Block
	for _, b := range blocks {
		b.claims = slices.DeleteFunc(b.claims, func(c blockClaim) bool { return c.client == client })
		if b.owner == client {
			b.owner = s.nextOwnerLocked(b)
			changed = append(changed, b)
		}
		out = append(out, blockOwner(b))
	}
	s.emitOwnerChangesLocked(changed)
	return out
}

func blockOwner(b *Block) BlockOwner {
	var owner *string
	if b.owner != "" {
		value := b.owner
		owner = &value
	}
	return BlockOwner{b.id, owner}
}

func (s *Session) ownerTargetsLocked(client string, ids []apitypes.BlockID) ([]*Block, error) {
	if s.state != 0 {
		return nil, ErrSessionClosing
	}
	if err := s.checkOwnerAttachedLocked(client); err != nil {
		return nil, err
	}
	if len(ids) == 0 {
		return s.openBlocksLocked(), nil
	}
	seen := make(map[apitypes.BlockID]bool, len(ids))
	blocks := make([]*Block, 0, len(ids))
	for _, id := range ids {
		if seen[id] {
			continue
		}
		b := s.blocks[id]
		if b == nil || b.state != 0 {
			return nil, validationErrorf("unknown block %s", id)
		}
		blocks = append(blocks, b)
		seen[id] = true
	}
	return blocks, nil
}

func (s *Session) openBlocksLocked() []*Block {
	blocks := s.blocksSnapshotLocked()
	slices.SortFunc(blocks, func(a, b *Block) int { return strings.Compare(a.id.String(), b.id.String()) })
	return blocks
}

func (s *Session) nextOwnerLocked(b *Block) string {
	var recent string
	for i := len(b.claims) - 1; i >= 0; i-- {
		claim := b.claims[i]
		if c := s.clients[claim.client]; c != nil && c.results != nil {
			if claim.take {
				return claim.client
			}
			if recent == "" {
				recent = claim.client
			}
		}
	}
	return recent
}

func (s *Session) clientLostLocked(id string) {
	var changed []*Block
	for _, b := range s.openBlocksLocked() {
		if b.owner == id {
			b.owner = s.nextOwnerLocked(b)
			changed = append(changed, b)
		}
	}
	s.emitOwnerChangesLocked(changed)
}

// ? Suspended claims are retained, but do not preempt an owner after reconnect.
func (s *Session) clientReconnectedLocked(id string) {
	var changed []*Block
	for _, b := range s.openBlocksLocked() {
		if b.owner == "" && s.nextOwnerLocked(b) == id {
			b.owner = id
			changed = append(changed, b)
		}
	}
	s.emitOwnerChangesLocked(changed)
}

func (s *Session) clientLeftLocked(id string) {
	s.disownBlocksLocked(id, s.openBlocksLocked())
}

func (s *Session) emitOwnerChangesLocked(blocks []*Block) {
	s.deliverOwnerChanges(blocks)
	s.sendOwnerChangesToBlocks(blocks)
}

func (s *Session) deliverOwnerChanges(blocks []*Block) {
	placed := false
	for _, b := range blocks {
		s.emitToListeners(apitypes.BlockOwnerChanged{BlockID: b.id, Owner: b.owner})
		placed = placed || b.placement == blockPlaced
	}
	if placed {
		s.viewRevision++
		s.emitToListeners(apitypes.SessionViewChanged{Revision: s.viewRevision})
	}
}

// ? Use the fixture's bounded block event queues for owner changes.
func (s *Session) sendOwnerChangesToBlocks(blocks []*Block) {
	for _, b := range blocks {
		if b.events == nil {
			continue
		}
		select {
		case b.events <- apitypes.BlockOwnerChanged{BlockID: b.id, Owner: b.owner}:
		default:
		}
	}
}

func (s *Session) checkOwnerAttachedLocked(id string) error {
	if c := s.clients[id]; c == nil || c.results == nil {
		return validationErrorf("client is not attached")
	}
	return nil
}
