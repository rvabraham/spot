//go:build !ghostty || !cgo

package terminal

import (
	"errors"

	"github.com/rvabraham/spot/server/blocks/terminal/internal/mux"
)

const SnapshotsAvailable = false

type Emulator struct{}

func (*Emulator) hasKittyImage(uint32) bool { return false }

func (Emulator) writeUntil(p []byte, _ mux.Boundary) (int, mux.Boundary, byte) { return len(p), 0, 0 }
func (*Emulator) Detach() error                                                { return nil }
func (*Emulator) Restore([]byte) error                                         { return nil }
func (*Emulator) HasKittyPlacements() bool                                     { return false }

func RestoreEmulator([]byte) (Emulator, error) {
	return Emulator{}, errors.New("not_supported: terminal snapshots require a Ghostty build")
}
func (Emulator) Grid() (int, int) { return 0, 0 }

func NewEmulator(int, int) (Emulator, error)               { return Emulator{}, nil }
func (Emulator) Close()                                    {}
func (Emulator) Write([]byte)                              {}
func (Emulator) AtGround() bool                            { return true }
func (Emulator) compressionActivity() uint64               { return 0 }
func (Emulator) compressScrollback() mux.CompressionResult { return mux.CompressionUnsupported }
func (Emulator) Resize(int, int, int, int) error           { return nil }
func (Emulator) Modes() any                                { return map[string]any{"modes": []any{}} }
func (Emulator) Mode(uint16) bool                          { return false }
func (Emulator) MouseTracking() bool                       { return false }
func (Emulator) HasSelectionGesture() bool                 { return false }
func (Emulator) ClearSelection()                           {}
func (Emulator) Select(MouseEvent, int, int, int, int) (string, error) {
	return "", errors.New("not_supported: terminal selection requires Ghostty")
}
func (Emulator) HyperlinkAt(int, int) string           { return "" }
func (Emulator) EncodeKey(in KeyInput) (string, error) { return in.Bytes(), nil }
func (Emulator) resetInputViewport() error             { return nil }
func (Emulator) EncodeMouse(MouseEvent, int, int, int, int) ([]byte, error) {
	return nil, errors.New("not_supported: terminal mouse requires Ghostty")
}
func (Emulator) ScrollViewport(int) error {
	return errors.New("not_supported: terminal scrolling requires Ghostty")
}
func (Emulator) Format(FormatReq) (string, bool, error) {
	return "", false, nil
}
func (Emulator) Snapshot() ([]byte, error) {
	return nil, errors.New("not_supported: terminal snapshots require a Ghostty build")
}
