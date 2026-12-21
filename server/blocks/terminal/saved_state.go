package terminal

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
)

const MaxSavedStateBytes = 16 << 20
const savedStateMagic = "rex-clean-terminal-v1\n"

type SavedState struct {
	Screen     []byte       `json:"screen"`
	Output     []byte       `json:"output"`
	CellWidth  int          `json:"cell_width"`
	CellHeight int          `json:"cell_height"`
	Resume     *SavedResume `json:"resume,omitempty"`
}

func SaveScreen(dst io.Writer, snapshot func() ([]byte, error), output []byte, width, height int) error {
	return SaveScreenWithResume(dst, snapshot, output, width, height, nil)
}

func SaveScreenWithResume(dst io.Writer, snapshot func() ([]byte, error), output []byte, width, height int, resume *SavedResume) error {
	state := SavedState{Output: output, CellWidth: width, CellHeight: height, Resume: resume}
	if err := state.capture(snapshot); err != nil {
		return err
	}
	return state.Write(dst)
}

func (s *SavedState) capture(snapshot func() ([]byte, error)) error {
	screen, err := snapshot()
	s.Screen = screen
	return err
}

func (s SavedState) Write(dst io.Writer) error {
	if _, err := io.WriteString(dst, savedStateMagic); err != nil {
		return err
	}
	return json.NewEncoder(dst).Encode(s)
}

func IsSavedState(data []byte) bool {
	return bytes.HasPrefix(data, []byte(savedStateMagic))
}

func ReadSavedState(data []byte) (SavedState, error) {
	var state SavedState
	payload, ok := bytes.CutPrefix(data, []byte(savedStateMagic))
	if !ok || len(data) > MaxSavedStateBytes {
		return state, errors.New("invalid terminal saved state")
	}
	if err := json.Unmarshal(payload, &state); err != nil {
		return state, err
	}
	if len(state.Screen) == 0 || len(state.Screen) > 8<<20 || len(state.Output) > 32<<10 ||
		state.CellWidth < 1 || state.CellHeight < 1 || state.CellWidth > 65535 || state.CellHeight > 65535 {
		return state, errors.New("invalid terminal saved screen or geometry")
	}
	return state, nil
}

func DecodeSavedScreen(src io.Reader) (SavedState, Emulator, error) {
	data, err := io.ReadAll(io.LimitReader(src, MaxSavedStateBytes+1))
	if err != nil {
		return SavedState{}, Emulator{}, err
	}
	state, err := ReadSavedState(data)
	if err != nil {
		return SavedState{}, Emulator{}, err
	}
	emu, err := RestoreEmulator(state.Screen)
	return state, emu, err
}
