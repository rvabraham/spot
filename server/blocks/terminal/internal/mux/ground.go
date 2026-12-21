package mux

import (
	"slices"
	"time"
)

type mutationKind uint8

const (
	mutateResize mutationKind = iota
	mutateTheme
	mutateClear
	mutateReset
)

type Mutation struct {
	kind  mutationKind
	apply func() error
	event chunkEncodable
}

func ResizeMutation(value ResizeAPC, apply func() error) Mutation {
	return Mutation{mutateResize, apply, value}
}

func DefaultColorsMutation(value ThemeAPC, apply func() error) Mutation {
	return Mutation{mutateTheme, apply, value}
}

func (t *Terminal) WriteTheme(p []byte) error {
	return t.Schedule(Mutation{kind: mutateTheme, apply: func() error {
		if t.vtWrite != nil {
			t.vtWrite(p)
		}
		return nil
	}, event: outputBytes(p)})
}

func coalesceGroundMutations(pending []Mutation, m Mutation) []Mutation {
	if m.kind == mutateResize || m.kind == mutateTheme {
		for i := len(pending) - 1; i >= 0; i-- {
			if pending[i].kind == mutateClear || pending[i].kind == mutateReset {
				break
			}
			if pending[i].kind == m.kind {
				pending = slices.Delete(pending, i, i+1)
				break
			}
		}
	}
	return append(pending, m)
}

func (t *Terminal) Schedule(m Mutation) error {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.closed {
		return errClosed
	}
	if err := t.restoreLocked(); err != nil {
		return err
	}
	t.stampActivityLocked()
	if t.atGround == nil || t.atGround() {
		return t.applyGroundMutationsLocked(append(t.takePendingGroundMutationsLocked(), m))
	}
	t.scheduleGroundMutationsLocked(m)
	return nil
}

func (t *Terminal) scheduleGroundMutationsLocked(m Mutation) {
	t.pendingGround = coalesceGroundMutations(t.pendingGround, m)
	if t.groundTimer == nil {
		timer := new(groundTimer)
		timer.timer = time.AfterFunc(250*time.Millisecond, func() {
			t.guarded(func() {
				t.mu.Lock()
				defer t.mu.Unlock()
				if t.groundTimer == timer && !t.closed {
					_ = t.forceGroundMutationsLocked()
				}
			})
		})
		t.groundTimer = timer
	}
}

type groundTimer struct{ timer *time.Timer }

func (t *Terminal) takePendingGroundMutationsLocked() []Mutation {
	if t.groundTimer != nil {
		t.groundTimer.timer.Stop()
		t.groundTimer = nil
	}
	pending := t.pendingGround
	t.pendingGround = nil
	return pending
}

func (t *Terminal) forceGroundMutationsLocked() error {
	if len(t.pendingGround) != 0 && t.atGround != nil && !t.atGround() {
		t.releasePendingAPCLocked()
		if t.vtWrite != nil {
			t.vtWrite([]byte{0x18})
		}
		t.enqueueBytesLocked([]byte{0x18})
	}
	return t.applyGroundMutationsLocked(t.takePendingGroundMutationsLocked())
}

func (t *Terminal) applyPendingGroundMutationsLocked() error {
	if len(t.pendingGround) != 0 && (t.atGround == nil || t.atGround()) {
		return t.applyGroundMutationsLocked(t.takePendingGroundMutationsLocked())
	}
	return nil
}

func (t *Terminal) applyGroundMutationsLocked(pending []Mutation) error {
	var first error
	for _, m := range pending {
		if m.apply != nil {
			if err := m.apply(); err != nil {
				if first == nil {
					first = err
				}
				continue
			}
		}
		if m.event != nil {
			t.enqueueEncodableLocked(m.event)
		}
	}
	return first
}

func (t *Terminal) Clear() error {
	p := outputBytes("\x1b[2J\x1b[3J\x1b[H")
	return t.Schedule(Mutation{kind: mutateClear, apply: func() error {
		if t.vtWrite != nil {
			t.vtWrite(p)
		}
		return nil
	}, event: p})
}

func (t *Terminal) Reset() error {
	p := outputBytes("\x1bc")
	return t.Schedule(Mutation{kind: mutateReset, apply: func() error {
		if t.vtWrite != nil {
			t.vtWrite(p)
		}
		return nil
	}, event: p})
}

func (t *Terminal) Resize(size ResizeAPC, apply func() error) error {
	return t.Schedule(ResizeMutation(size, apply))
}

func (t *Terminal) SetPendingResizeOwner(owner string) {
	t.mu.Lock()
	defer t.mu.Unlock()
	for i := len(t.pendingGround) - 1; i >= 0; i-- {
		if resize, ok := t.pendingGround[i].event.(ResizeAPC); ok {
			resize.Owner = owner
			t.pendingGround[i].event = resize
			return
		}
	}
}

func (t *Terminal) SetDefaultColors(colors ThemeAPC, apply func() error) error {
	if err := colors.Validate(); err != nil {
		return err
	}
	return t.Schedule(DefaultColorsMutation(colors, apply))
}
