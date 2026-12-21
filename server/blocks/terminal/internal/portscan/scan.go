package portscan

import (
	"cmp"
	"context"
	"errors"
	"net/netip"
	"slices"
)

type Target struct {
	PID int
	TTY uint32
}

func (t Target) validate() error {
	if t.PID < 2 {
		return errors.New("invalid port scan PID")
	}
	return nil
}

type Listener struct {
	AddrPort netip.AddrPort
	PID      int
}

type Result struct {
	Listeners  []Listener
	Unreadable []int
	Err        error
}

func (r Result) Incomplete() bool { return len(r.Unreadable) != 0 }

type Scanner struct{ s scanner }

func (s *Scanner) Scan(ctx context.Context, targets []Target) []Result {
	return s.s.scan(ctx, targets)
}

type holder struct {
	Listener
	start uint64
}

type holders struct{ list []holder }

func (h *holders) reset() { h.list = h.list[:0] }

func (h *holders) appendTo(dst []Listener) []Listener {
	slices.SortFunc(h.list, func(a, b holder) int {
		if n := compareAddrPort(a.AddrPort, b.AddrPort); n != 0 {
			return n
		}
		if n := cmp.Compare(a.start, b.start); n != 0 {
			return n
		}
		return cmp.Compare(a.PID, b.PID)
	})
	for _, item := range h.list {
		if len(dst) == 0 || dst[len(dst)-1].AddrPort != item.AddrPort {
			dst = append(dst, item.Listener)
		}
	}
	return dst
}

func compareAddrPort(a, b netip.AddrPort) int {
	if n := cmp.Compare(a.Port(), b.Port()); n != 0 {
		return n
	}
	return a.Addr().Compare(b.Addr())
}

func sortCompact(pids []int) []int {
	slices.Sort(pids)
	return slices.Compact(pids)
}
