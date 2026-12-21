package session

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"

	"github.com/rvabraham/spot/server/sdk/apitypes"
)

// ? Local creator/lifecycle contract while the Spot SDK interfaces are reconstructed.
type BlockImplementation interface {
	Close() error
}

type BlockFactory func(context.Context, BlockRecord) (BlockImplementation, error)

type blockFactoryKey struct{}

// BlockFactoryContext returns the session and request context of a factory invocation.
func BlockFactoryContext(ctx context.Context) (apitypes.SessionID, context.Context) {
	value, _ := ctx.Value(blockFactoryKey{}).(struct {
		id      apitypes.SessionID
		request context.Context
	})
	return value.id, value.request
}

// ? Clean recipient interface; Spot translates these payloads into SDK block events.
type BlockEventReceiver interface {
	SessionEvent(context.Context, apitypes.SessionEventPayload)
}

func (s *Session) RegisterCreator(name string, factory BlockFactory) error {
	if !creatorNamePattern.MatchString(name) || factory == nil {
		return validationErrorf("invalid creator %q", name)
	}
	return s.commitCreatorRegistration(&Creator{name: name, factory: factory})
}

func (s *Session) commitCreatorRegistration(creator *Creator) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.state != 0 {
		return ErrSessionClosing
	}
	if s.creators[creator.name] != nil {
		return validationErrorf("creator %q already registered", creator.name)
	}
	s.creators[creator.name] = creator
	return nil
}

func (s *Session) NewBlock(ctx context.Context, flavor string, options ...BlockOption) (*Block, error) {
	if err := validateBlockFlavor(flavor); err != nil {
		return nil, err
	}
	config, err := applyBlockOptions(options...)
	if err != nil {
		return nil, err
	}
	var raw json.RawMessage
	if config.options != nil {
		raw, err = json.Marshal(config.options)
		if err != nil {
			return nil, err
		}
	}
	creator, _, _ := splitQualifiedFlavor(flavor)
	return s.RegisterBlock(ctx, BlockRecord{
		BlockID: apitypes.NewBlockID(), CreatorName: creator, Flavor: flavor,
		Label: config.label, Options: raw,
	})
}

// ? The fixture creator consumes a record rather than a native SDK registration request.
func (s *Session) RegisterBlock(ctx context.Context, record BlockRecord) (*Block, error) {
	return s.register(ctx, record, nil)
}

func (s *Session) RegisterRemoteBlock(ctx context.Context, record BlockRecord, factory BlockFactory) (*Block, error) {
	if record.Host == "" || factory == nil {
		return nil, validationErrorf("remote block requires a host and factory")
	}
	return s.register(ctx, record, factory)
}

func (s *Session) register(ctx context.Context, record BlockRecord, factory BlockFactory) (*Block, error) {
	if record.BlockID.IsZero() {
		return nil, validationErrorf("block_id is required")
	}
	pending, err := s.registerPending(record, factory)
	if err != nil {
		return nil, err
	}
	return pending.Start(ctx)
}

func (s *Session) registerBlock(ctx context.Context, record BlockRecord, factory BlockFactory) (*Block, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	s.mu.Lock()
	if s.state != 0 {
		s.mu.Unlock()
		return nil, ErrSessionClosing
	}
	var restore BlockFactory
	if factory == nil {
		creator := s.creators[record.CreatorName]
		if creator == nil || record.Host != "" {
			s.mu.Unlock()
			return nil, &BlockUnavailableError{BlockID: record.BlockID, Flavor: record.Flavor}
		}
		factory, restore = creator.factory, creator.restore
	}
	if err := s.blockLimiter.acquire(); err != nil {
		s.mu.Unlock()
		return nil, err
	}
	s.blockCloses.Add(1)
	s.mu.Unlock()
	defer s.blockCloses.Done()
	blockCtx, cancel := context.WithCancel(s.ctx)
	stop := context.AfterFunc(ctx, cancel)
	factoryCtx := context.WithValue(blockCtx, blockFactoryKey{}, struct {
		id      apitypes.SessionID
		request context.Context
	}{s.id, ctx})
	payload := record.Snapshot
	var impl BlockImplementation
	var err error
	if len(payload) != 0 {
		switch {
		case s.decodeSnapshot == nil:
			err = errors.New("snapshot decoder is required")
		case len(payload) > maxSnapshotBytes:
			err = errors.New("snapshot exceeds record limit")
		default:
			err = s.decodeSnapshot(blockCtx, payload)
		}
	}
	if err == nil {
		if len(payload) != 0 && restore != nil {
			impl, err = restoreFromCreator(factoryCtx, restore, record)
		} else {
			record.Snapshot = nil
			impl, err = restoreFromCreator(factoryCtx, factory, record)
			if err == nil && len(payload) != 0 {
				if restorer, ok := impl.(BlockSnapshotRestorer); ok {
					err = restorer.RestoreSnapshot(blockCtx, bytes.NewReader(payload))
				} else {
					err = errors.New("snapshot restorer is required")
				}
			}
		}
	}
	stop()
	if err == nil {
		err = blockCtx.Err()
	}
	if err == nil {
		err = ctx.Err()
	}
	if err == nil && impl == nil {
		err = errors.New("creator returned no block")
	}
	defer func() {
		if err != nil {
			cancel()
			if impl != nil {
				_ = impl.Close()
			}
			s.blockLimiter.release()
		}
	}()
	if err != nil {
		return nil, err
	}
	if record.Label.IsZero() {
		record.Label = s.defaultBlockLabel(record.BlockID, record.Flavor)
	}
	block := &Block{
		session: s, id: record.BlockID, label: record.Label, creatorName: record.CreatorName,
		flavor: record.Flavor, hostID: record.HostID, host: record.Host, options: append(json.RawMessage(nil), record.Options...),
		impl: impl, ctx: blockCtx, cancel: cancel, attached: true,
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.state != 0 {
		err = ErrSessionClosing
		return nil, err
	}
	if _, exists := s.blocks[block.id]; exists {
		err = validationErrorf("duplicate block %s", block.id)
		return nil, err
	}
	s.blocks[block.id] = block
	startBlockLoop(block)
	return block, nil
}

func startBlockLoop(block *Block) {
	if receiver, ok := block.impl.(BlockEventReceiver); ok {
		block.events = make(chan apitypes.SessionEventPayload, 16)
		block.loopDone = make(chan struct{})
		go blockLoop(block, receiver)
	}
}

func blockLoop(block *Block, receiver BlockEventReceiver) {
	defer close(block.loopDone)
	for block.ctx.Err() == nil {
		select {
		case <-block.ctx.Done():
			return
		case event := <-block.events:
			receiver.SessionEvent(block.ctx, event)
		}
	}
}

func (s *Session) WithBlock(id apitypes.BlockID, call func(*Block) error) error {
	return s.withBlockOrQueue(nil, id, call)
}

// ? Inspect a fixture implementation while its block is live.
func (s *Session) WithBlockImplementation(id apitypes.BlockID, call func(BlockImplementation) error) error {
	return s.WithBlock(id, func(block *Block) error { return call(block.impl) })
}

// ? Await readiness instead of serializing work in the native per-block event queue.
func (s *Session) withBlockOrQueue(ctx context.Context, id apitypes.BlockID, call func(*Block) error) error {
	if ctx != nil {
		if _, err := s.WaitBlockStarted(ctx, id); err != nil {
			return err
		}
	}
	s.mu.Lock()
	block := s.blocks[id]
	if s.state != 0 || block == nil || !s.enterCallLocked(block) {
		s.mu.Unlock()
		return ErrBlockNotFound
	}
	s.mu.Unlock()
	defer s.exitCall(block)
	return call(block)
}
