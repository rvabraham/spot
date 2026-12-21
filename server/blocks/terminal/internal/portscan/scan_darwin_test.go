//go:build darwin && cgo

package portscan

import (
	"context"
	"net"
	"net/netip"
	"os"
	"slices"
	"testing"
)

func TestTrackerReportsListenerAndRemoval(t *testing.T) {
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	self := os.Getpid()
	want := Listener{listener.Addr().(*net.TCPAddr).AddrPort(), self}
	var tracker Tracker[string]
	defer tracker.Close()
	if err := tracker.Add("terminal", Target{PID: self}); err != nil {
		t.Fatal(err)
	}
	result := tracker.Poll(context.Background(), []string{"terminal", "terminal"})
	if len(result.Changes) != 1 || !slices.Contains(result.Changes[0].Listeners, want) {
		t.Fatalf("listener absent from poll: %+v", result)
	}
	if got := tracker.Poll(context.Background(), nil); len(got.Changes) != 0 {
		t.Fatalf("unchanged scan: %+v", got)
	}
	if err := listener.Close(); err != nil {
		t.Fatal(err)
	}
	result = tracker.Poll(context.Background(), nil)
	if len(result.Changes) != 1 || slices.Contains(result.Changes[0].Listeners, want) {
		t.Fatalf("closed listener was retained: %+v", result)
	}
	tracker.Remove("terminal")
	if tracker.Len() != 0 || tracker.Listeners("terminal") != nil {
		t.Fatal("removed target was retained")
	}
}

func TestHoldersChooseOldest(t *testing.T) {
	addr := netip.MustParseAddrPort("127.0.0.1:99")
	h := holders{list: []holder{{Listener{addr, 2}, 3}, {Listener{addr, 4}, 1}}}
	if got := h.appendTo(nil); len(got) != 1 || got[0].PID != 4 {
		t.Fatal(got)
	}
}
