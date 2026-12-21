package session

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"iter"
	"slices"
	"strings"

	"github.com/rvabraham/spot/server/sdk/apitypes"
)

// ? The sentinel's message is recovered; its source name is inferred.
var ErrInvalidBlockFlavor = errors.New("invalid block flavor")

// ? Remaining fields and block lifecycle are not reconstructed yet.
type Block struct {
	session      *Session
	id           apitypes.BlockID
	label        apitypes.Label
	placement    blockPlacementState
	creatorName  string
	flavor       string
	hostID       string
	host         string
	owner        string
	claims       []blockClaim
	state        blockState
	attached     bool
	gate         blockCallGate
	options      json.RawMessage
	impl         BlockImplementation
	availability *apitypes.BlockAvailability
	ctx          context.Context
	cancel       context.CancelFunc
	events       chan apitypes.SessionEventPayload
	loopDone     chan struct{}
}

type blockState uint8
type blockPlacementState uint8

// ? The enum names are inferred.
const (
	blockDetached blockPlacementState = iota
	blockPlacing
	blockPlaced
)

func (b *Block) ID() apitypes.BlockID { return b.id }

func (b *Block) Label() apitypes.Label {
	b.session.mu.RLock()
	defer b.session.mu.RUnlock()
	return b.label
}

func (b *Block) CreatorName() string { return b.creatorName }
func (b *Block) Flavor() string      { return b.flavor }
func (b *Block) HostID() string      { return b.hostID }

func (s *Session) SetBlockAvailability(id apitypes.BlockID, availability *apitypes.BlockAvailability) {
	s.mu.Lock()
	b := s.blocks[id]
	if b == nil || b.state != 0 || s.state != 0 {
		s.mu.Unlock()
		return
	}
	b.availability = availability
	s.viewRevision++
	revision := s.viewRevision
	s.mu.Unlock()
	s.emitEvent(apitypes.BlockAvailabilityChanged{BlockID: id, Availability: availability})
	view := apitypes.SessionViewChanged{Revision: revision}
	if availability == nil {
		s.emitEvent(view)
	} else {
		s.emitToListeners(view)
	}
}

func (b *Block) DescribeAPI() CreatorAPIDescriptor {
	b.session.mu.RLock()
	defer b.session.mu.RUnlock()
	if creator := b.session.creators[b.creatorName]; creator != nil {
		return creator.DescribeAPI()
	}
	return nil
}

func (b *Block) Window() *Window {
	s := b.session
	s.mu.RLock()
	defer s.mu.RUnlock()
	w, _, _ := s.blockPlacement(b.id)
	return w
}

func (b *Block) detachPlacementErrLocked() error {
	if b.state != 0 {
		return fmt.Errorf("%w: %s", ErrBlockNotFound, b.id)
	}
	switch b.placement {
	case blockDetached:
		return fmt.Errorf("%w: %s", ErrBlockDetached, b.id)
	case blockPlacing:
		return fmt.Errorf("%w: %s", ErrBlockPlacing, b.id)
	case blockPlaced:
		return nil
	default:
		panic("session: block has invalid placement state")
	}
}

func (s *Session) blocksSnapshot() []*Block {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.blocksSnapshotLocked()
}

func (s *Session) blocksSnapshotLocked() []*Block {
	blocks := make([]*Block, 0, len(s.blocks))
	for _, block := range s.blocks {
		if block.state == 0 {
			blocks = append(blocks, block)
		}
	}
	slices.SortFunc(blocks, func(a, b *Block) int {
		return strings.Compare(a.id.String(), b.id.String())
	})
	return blocks
}

func (s *Session) Blocks() iter.Seq[*Block] {
	return slices.Values(s.blocksSnapshot())
}

func (s *Session) Block(id apitypes.BlockID) (*Block, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	block, ok := s.blocks[id]
	if !ok || block.state != 0 {
		return nil, false
	}
	return block, true
}

func (s *Session) SetBlockLabel(id apitypes.BlockID, label apitypes.Label) (uint64, error) {
	label, err := normalizeLabel(label)
	if err != nil {
		return 0, err
	}
	s.mu.Lock()
	if s.state != 0 {
		s.mu.Unlock()
		return 0, ErrSessionClosing
	}
	block, ok := s.blocks[id]
	if !ok || block.state != 0 {
		s.mu.Unlock()
		return 0, ErrBlockNotFound
	}
	if label.IsZero() {
		label = s.defaultBlockLabel(id, block.flavor)
	}
	changed := block.label != label && block.placement == blockPlaced
	block.label = label
	if changed {
		s.viewRevision++
		s.emitActiveWindowChangedLocked()
	}
	revision := s.viewRevision
	s.mu.Unlock()
	if changed {
		s.emitEvent(apitypes.SessionViewChanged{Revision: revision})
	}
	return revision, nil
}

type BlockOption interface {
	applyBlock(*blockConfig) error
}

type blockConfig struct {
	label   apitypes.Label
	options any
	// ? The SDK identity type is represented locally until sdk/block is reconstructed.
	identity      *blockIdentity
	restore       bool
	restoreSrc    fs.FS
	placementHold bool
}

type blockIdentity struct {
	SessionID apitypes.SessionID
	BlockID   apitypes.BlockID
}

type blockOptionFunc func(*blockConfig) error

func (f blockOptionFunc) applyBlock(config *blockConfig) error {
	return f(config)
}

func WithBlockLabel(label apitypes.Label) BlockOption {
	return blockOptionFunc(func(config *blockConfig) error {
		normalized, err := normalizeLabel(label)
		if err != nil {
			return err
		}
		config.label = normalized
		return nil
	})
}

func WithBlockOptions(options any) BlockOption {
	return blockOptionFunc(func(config *blockConfig) error {
		config.options = options
		return nil
	})
}

func withPlacementHold() BlockOption {
	return blockOptionFunc(func(config *blockConfig) error {
		config.placementHold = true
		return nil
	})
}

func applyBlockOptions(options ...BlockOption) (blockConfig, error) {
	var config blockConfig
	for _, option := range options {
		if option != nil {
			if err := option.applyBlock(&config); err != nil {
				return blockConfig{}, err
			}
		}
	}
	return config, nil
}

func validateBlockFlavor(flavor string) error {
	if flavor == "" {
		return fmt.Errorf("%w: flavor is required", ErrInvalidBlockFlavor)
	}
	if _, _, ok := splitQualifiedFlavor(flavor); !ok {
		return fmt.Errorf("%w: %q", ErrInvalidBlockFlavor, flavor)
	}
	return nil
}
