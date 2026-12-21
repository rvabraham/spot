package mux

import (
	"encoding/json"
	"fmt"
	"strconv"
	"time"
)

type ResizeAPC struct {
	Cols, Rows, CellWidth, CellHeight int
	Owner                             string
}

func (r ResizeAPC) Encode(dst []byte, nonce uint64) []byte {
	owner := "null"
	if r.Owner != "" {
		owner = strconv.Quote(r.Owner)
	}
	return fmt.Appendf(dst, "\x1b_rex1;%d;{\"type\":\"resize\",\"cols\":%d,\"rows\":%d,\"cell_width_px\":%d,\"cell_height_px\":%d,\"owner\":%s}\x1b\\",
		nonce, r.Cols, r.Rows, r.CellWidth, r.CellHeight, owner)
}

func (r ResizeAPC) EncodedLenBudget() int { return len(r.Encode(nil, ^uint64(0))) }

type ChildExitedAPC struct {
	ExitCode int
	Error    string
	Runtime  time.Duration
}

func (e ChildExitedAPC) Encode(dst []byte, nonce uint64) []byte {
	return fmt.Appendf(dst, "\x1b_rex1;%d;{\"type\":\"child_exited\",\"exit_code\":%d}\x1b\\", nonce, e.ExitCode)
}

func (e ChildExitedAPC) EncodedLenBudget() int { return len(e.Encode(nil, ^uint64(0))) }

type ThemeAPC struct{ DefaultColors json.RawMessage }

func (e ThemeAPC) Encode(dst []byte, nonce uint64) []byte {
	return fmt.Appendf(dst, "\x1b_rex1;%d;{\"type\":\"theme\",\"default_colors\":%s}\x1b\\", nonce, e.DefaultColors)
}

func (e ThemeAPC) EncodedLenBudget() int { return len(e.Encode(nil, ^uint64(0))) }

func (e ThemeAPC) Equal(a ThemeAPC) bool { return string(e.DefaultColors) == string(a.DefaultColors) }
func (e ThemeAPC) IsZero() bool          { return len(e.DefaultColors) == 0 }
func (e ThemeAPC) Validate() error {
	if !json.Valid(e.DefaultColors) {
		return fmt.Errorf("invalid terminal default colors")
	}
	return nil
}
