package server

import (
	"context"
	"errors"
	"testing"

	"github.com/rvabraham/spot/server/internal/session"
	"github.com/rvabraham/spot/server/sdk/apitypes"
)

type recordingPersister struct {
	session apitypes.SessionID
	block   apitypes.BlockID
	err     error
}

func (p *recordingPersister) Checkpoint(id apitypes.SessionID, block *session.Block) {
	p.session, p.block = id, block.ID()
}

func (p *recordingPersister) Close(context.Context) error { return p.err }

func TestPersisterCheckpoint(t *testing.T) {
	s := NewConfig(Config{})
	t.Cleanup(func() { _ = s.Close() })
	sess, err := s.Sessions().create(session.WithCreator("local", func(context.Context, session.BlockRecord) (session.BlockImplementation, error) {
		return fixtureBlock{}, nil
	}))
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	block, err := sess.NewBlock(ctx, "local.Terminal")
	if err != nil {
		t.Fatal(err)
	}
	p := &recordingPersister{err: errors.New("fixture flush failed")}
	s.SetPersister(p)
	if err := sess.CheckpointBlock(ctx, block.ID()); err != nil {
		t.Fatal(err)
	}
	if p.session != sess.ID() || p.block != block.ID() {
		t.Fatalf("recorded checkpoint = %v %v", p.session, p.block)
	}
	s.SetPersister(nil)
	p.block = apitypes.BlockID{}
	if err := sess.CheckpointBlock(ctx, block.ID()); err != nil || !p.block.IsZero() {
		t.Fatalf("checkpoint after removing persister = %v, %v", p.block, err)
	}
	s.SetPersister(p)
	if err := s.Close(); !errors.Is(err, p.err) {
		t.Fatalf("close error = %v", err)
	}
}
