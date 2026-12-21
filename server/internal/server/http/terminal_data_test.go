package http

import (
	"bytes"
	"testing"

	"github.com/rvabraham/spot/server/blocks/terminal"
)

func TestTerminalReplayOffsets(t *testing.T) {
	mux := terminal.NewOutputMux(func() ([]byte, error) { return []byte("snap"), nil }, nil)
	defer mux.Close()
	r := terminal.ResizeAPC{Cols: 80, Rows: 24}
	prefix := r.Encode([]byte("snap"), 17)
	start := uint64(len(prefix))
	lease, err := mux.RegisterLease(17, r, 8, func() {})
	if err != nil {
		t.Fatal(err)
	}
	stream := &terminalData{lease: lease}
	_, _ = mux.Write([]byte("abcde"))
	if p, _, gap, _ := lease.Chunk(0, maxDataFrame); gap || !bytes.Equal(p, prefix) {
		t.Fatalf("snapshot: %q, gap=%v", p, gap)
	}
	_, _ = mux.Write([]byte("fghi"))
	if _, _, gap, _ := lease.Chunk(start, maxDataFrame); !gap {
		t.Fatal("evicted offset accepted")
	}
	var replay []byte
	offset := start + 2
	for {
		p, wait, gap, _ := lease.Chunk(offset, maxDataFrame)
		if gap {
			t.Fatal("retained offset rejected")
		}
		if wait != nil {
			break
		}
		replay = append(replay, p...)
		offset += uint64(len(p))
	}
	if !bytes.Equal(replay, []byte("cdefghi")) {
		t.Fatalf("replay: %q", replay)
	}
	lease.MarkSent(offset)
	if stream.rejectOffset(start) != 3 || stream.rejectOffset(start+2) != 0 {
		t.Fatal("initial resume should accept retained offsets only")
	}
	lease.SealCatchup()
	if stream.rejectOffset(offset-1) != 3 || stream.rejectOffset(offset) != 0 || stream.rejectOffset(offset+1) != 5 {
		t.Fatal("catch-up retry should reject below-floor and future offsets distinctly")
	}
}

func TestTerminalLeaseCompletionAndNonce(t *testing.T) {
	mux := terminal.NewOutputMux(nil, nil)
	defer mux.Close()
	resize := terminal.ResizeAPC{Cols: 80, Rows: 24}
	exit := terminal.ChildExitedAPC{ExitCode: -1}
	cancelled := false
	for _, nonce := range []uint64{17, 1234} {
		lease, err := mux.RegisterLease(nonce, resize, terminalReplayBytes, func() { cancelled = true })
		if err != nil {
			t.Fatal(err)
		}
		if nonce == 17 {
			mux.Complete(exit)
		}
		initial, _, _, _ := lease.Chunk(0, maxDataFrame)
		if !bytes.Equal(initial, resize.Encode(nil, nonce)) {
			t.Fatalf("resize for nonce %d: %q", nonce, initial)
		}
		offset := uint64(len(initial))
		payload, _, gap, _ := lease.Chunk(offset, maxDataFrame)
		if gap || !bytes.Equal(payload, exit.Encode(nil, nonce)) {
			t.Fatalf("exit for nonce %d: %q, gap=%v", nonce, payload, gap)
		}
		if _, _, _, finished := lease.Chunk(offset+uint64(len(payload)), maxDataFrame); !finished {
			t.Fatal("expected completion after final bytes")
		}
	}
	mux.CancelLeases()
	if !cancelled {
		t.Fatal("closing the terminal did not cancel its leases")
	}
}
