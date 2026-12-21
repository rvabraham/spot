package terminal

import (
	"bytes"
	"encoding/json"
	"fmt"
	"html"
	"io"
	"strings"
)

type Screen string

func (s Screen) IsAlternate() bool { return s == "alternate" }

type InputModeResp struct {
	Echo      bool `json:"echo"`
	Canonical bool `json:"canonical"`
	Signals   bool `json:"signals"`
}

type WriteReq struct {
	Data string `json:"data"`
}

func (r WriteReq) WriteToTerminal(w io.Writer) (map[string]int, error) {
	n, err := io.WriteString(w, r.Data)
	return map[string]int{"bytes_written": n}, err
}

func WriteAPI(w io.Writer, args json.RawMessage) (any, error) {
	var req WriteReq
	if err := json.Unmarshal(args, &req); err != nil {
		return nil, err
	}
	return req.WriteToTerminal(w)
}

func TitleReply(title string, owner *ProcessRef) map[string]any {
	reply := map[string]any{"title": title}
	if owner != nil {
		reply["owner"] = owner
	}
	return reply
}

func PwdReply(pwd string, owner *ProcessRef) map[string]any {
	if pwd == "" {
		return map[string]any{}
	}
	reply := map[string]any{"pwd": pwd}
	if owner != nil {
		reply["owner"] = owner
	}
	return reply
}

type ModeStatus struct {
	Name    string `json:"name"`
	Number  uint16 `json:"number"`
	ANSI    bool   `json:"ansi,omitempty"`
	Set     bool   `json:"set"`
	Default bool   `json:"default,omitempty"`
}

func ModesReply(screen Screen, modes []ModeStatus) map[string]any {
	return map[string]any{"screen": screen, "modes": modes}
}

func Clear(write func([]byte)) { write([]byte("\x1b[2J\x1b[3J\x1b[H")) }

func Reset(write func([]byte)) { write([]byte("\x1bc")) }

type FormatReq struct {
	Format               string `json:"format"`
	Trim                 bool   `json:"trim"`
	Unwrap               bool   `json:"unwrap"`
	ExtraCharsets        bool   `json:"extra_charsets"`
	ExtraCursor          bool   `json:"extra_cursor"`
	ExtraHyperlink       bool   `json:"extra_hyperlink"`
	ExtraKeyboard        bool   `json:"extra_keyboard"`
	ExtraKittyKeyboard   bool   `json:"extra_kitty_keyboard"`
	ExtraModes           bool   `json:"extra_modes"`
	ExtraPalette         bool   `json:"extra_palette"`
	ExtraProtection      bool   `json:"extra_protection"`
	ExtraPwd             bool   `json:"extra_pwd"`
	ExtraScrollingRegion bool   `json:"extra_scrolling_region"`
	ExtraStyle           bool   `json:"extra_style"`
	ExtraTabstops        bool   `json:"extra_tabstops"`
	MaxBytes             int    `json:"max_bytes"`
}

type FormatOptions struct {
	Kind         string
	Trim, Unwrap bool
	Extras       uint32
}

func (r FormatReq) Capture(results *Results, emulator func(FormatReq) (string, bool, error), fallback func(bool) []byte, palette []byte) (any, error) {
	if text, formatted, err := emulator(r); err != nil {
		return nil, err
	} else if formatted {
		return results.FirstPart(text, r.MaxBytes)
	}
	output := fallback(r.Unwrap || r.Format == "vt")
	if r.Format == "vt" && r.ExtraPalette {
		output = append(bytes.Clone(palette), output...)
	}
	text := string(output)
	if r.Trim {
		text = strings.TrimRight(text, "\n")
	}
	if r.Format == "html" {
		text = "<pre>" + html.EscapeString(text) + "</pre>"
	}
	return results.FirstPart(text, r.MaxBytes)
}

func (r FormatReq) FormatterOptions() (FormatOptions, error) {
	kind, err := r.formatterFormat()
	return FormatOptions{Kind: kind, Trim: r.Trim, Unwrap: r.Unwrap, Extras: r.formatterExtras()}, err
}

func (r FormatReq) formatterExtras() uint32 {
	var mask uint32
	for bit, enabled := range [...]bool{
		r.ExtraPalette, r.ExtraModes, r.ExtraScrollingRegion, r.ExtraTabstops,
		r.ExtraPwd, r.ExtraKeyboard, r.ExtraCursor, r.ExtraStyle,
		r.ExtraHyperlink, r.ExtraProtection, r.ExtraKittyKeyboard, r.ExtraCharsets,
	} {
		if enabled {
			mask |= 1 << bit
		}
	}
	return mask
}

func (r FormatReq) Validate() error {
	if r.MaxBytes < 0 {
		return fmt.Errorf("max_bytes must not be negative")
	}
	_, err := r.formatterFormat()
	return err
}

func (r FormatReq) formatterFormat() (string, error) {
	switch r.Format {
	case "":
		return "text", nil
	case "text", "html", "vt":
		return r.Format, nil
	default:
		return "", fmt.Errorf("invalid format %q: expected text, html, or vt", r.Format)
	}
}

type BlobReadReq struct {
	ID       uint64 `json:"id"`
	Offset   int    `json:"offset"`
	MaxBytes int    `json:"max_bytes"`
}

func (r BlobReadReq) Validate() error {
	if r.Offset < 0 {
		return fmt.Errorf("offset must not be negative")
	}
	if r.MaxBytes < 0 {
		return fmt.Errorf("max_bytes must not be negative")
	}
	return nil
}

type ClipboardReadReq BlobReadReq

func (r ClipboardReadReq) Validate() error { return BlobReadReq(r).Validate() }
