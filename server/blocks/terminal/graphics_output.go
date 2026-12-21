package terminal

import (
	"time"

	"github.com/rvabraham/spot/server/blocks/terminal/internal/mux"
)

type GraphicsOutput = mux.GraphicsOutput

type ResizeAPC = mux.ResizeAPC
type OutputMux = mux.Terminal
type OutputLease = mux.Lease
type ChildExitedAPC = mux.ChildExitedAPC

func NewOutputMux(snapshot func() ([]byte, error), output func([]byte)) *OutputMux {
	return mux.New(snapshot, mux.WithVT(output, nil))
}

func (t *Emulator) NewOutputMux(observe func([]byte), guard func(func()), park func()) *OutputMux {
	options := []mux.Option{mux.WithGuard(guard), mux.WithReaderParking(2*time.Second, park)}
	if SnapshotsAvailable {
		options = append(options,
			mux.WithVT(func(p []byte) { t.Write(p) }, func() bool { return t.AtGround() }),
			mux.WithVTBoundaries(func(p []byte, mask mux.Boundary) (int, mux.Boundary, byte) { return t.writeUntil(p, mask) }, observe),
			mux.WithKittyImages(t.hasKittyImage),
			mux.WithIdleSuspend(time.Minute, "", t),
			mux.WithScrollbackCompression(250*time.Millisecond, func() uint64 { return t.compressionActivity() }, func() mux.CompressionResult { return t.compressScrollback() }, guard))
	} else {
		options = append(options, mux.WithVT(observe, nil))
		return mux.New(nil, options...)
	}
	return mux.New(func() ([]byte, error) { return t.Snapshot() }, options...)
}
