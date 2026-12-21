package poller

import (
	"os"
	"testing"
	"time"
)

func TestWatchReadable(t *testing.T) {
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	defer w.Close()
	called := make(chan struct{}, 2)
	canceled, err := WatchReadable(int(r.Fd()), func() { t.Error("canceled watch fired") })
	if err != nil {
		t.Fatal(err)
	}
	canceled()
	stop, err := WatchReadable(int(r.Fd()), func() { called <- struct{}{} })
	if err != nil {
		t.Fatal(err)
	}
	defer stop()
	if _, err := w.Write([]byte{1}); err != nil {
		t.Fatal(err)
	}
	select {
	case <-called:
	case <-time.After(time.Second):
		t.Fatal("readable pipe did not wake the poller")
	}
}
