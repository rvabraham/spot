package netapi

import (
	"context"
	"sync"
	"sync/atomic"
)

type OrderedGate struct {
	held chan struct{}
	init sync.Once
}

func (g *OrderedGate) makeHeld() { g.held = make(chan struct{}, 1) }

func (g *OrderedGate) Acquire(ctx context.Context) error {
	g.init.Do(g.makeHeld)
	if err := ctx.Err(); err != nil {
		return err
	}
	select {
	case g.held <- struct{}{}:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (g *OrderedGate) Release() {
	g.init.Do(g.makeHeld)
	select {
	case <-g.held:
	default:
		panic("release of unheld ordered gate")
	}
}

type OrderedTurn struct {
	id, after string
	onRelease func(*OrderedTurn)
	state     atomic.Uint32
}

func (t *OrderedTurn) ID() string { return t.id }

func (t *OrderedTurn) Finish() bool { return !t.state.CompareAndSwap(0, 2) }

type orderedTurnKey struct{}

func WithOrderedTurn(ctx context.Context, id, after string, release func(*OrderedTurn)) (context.Context, *OrderedTurn) {
	turn := &OrderedTurn{id: id, after: after, onRelease: release}
	return context.WithValue(ctx, orderedTurnKey{}, turn), turn
}

func ReleaseOrderedTurn(ctx context.Context) bool {
	turn, _ := ctx.Value(orderedTurnKey{}).(*OrderedTurn)
	if turn == nil || !turn.state.CompareAndSwap(0, 1) {
		return false
	}
	if turn.onRelease != nil {
		turn.onRelease(turn)
	}
	return true
}

func OrderedAfter(ctx context.Context) (string, bool) {
	turn, _ := ctx.Value(orderedTurnKey{}).(*OrderedTurn)
	if turn == nil || turn.after == "" {
		return "", false
	}
	return turn.after, true
}
