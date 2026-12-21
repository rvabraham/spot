package terminal

import (
	"encoding/json"
	"fmt"
	"io"
	"strings"
	"sync/atomic"
	"time"
	"unicode"
)

type InputActivity struct {
	latest atomic.Int64
}

func (a *InputActivity) Note() {
	a.latest.Store(time.Now().UnixNano() + 1)
}

func (a *InputActivity) LastInput() time.Time {
	if nanos := a.latest.Load(); nanos != 0 {
		return time.Unix(0, nanos-1)
	}
	return time.Time{}
}

func DispatchInput(kind string, payload json.RawMessage, key func(KeyInput) (bool, error), paste, focus func(string) error, mouse func(MouseEvent) error, wheel func(WheelEvent) error) error {
	switch kind {
	case "mouse":
		var event MouseEvent
		if err := json.Unmarshal(payload, &event); err != nil {
			return err
		}
		if err := event.Validate(); err != nil {
			return err
		}
		return mouse(event)
	case "wheel":
		var event WheelEvent
		if err := json.Unmarshal(payload, &event); err != nil {
			return err
		}
		if err := event.Validate(); err != nil {
			return err
		}
		return wheel(event)
	}
	var args KeyInput
	if err := json.Unmarshal(payload, &args); err != nil {
		return err
	}
	switch kind {
	case "paste":
		return paste(args.Text)
	case "focus":
		return focus(args.Action)
	case "key":
		if handled, err := key(args); handled {
			return err
		}
	}
	return fmt.Errorf("not_supported: terminal input %s %q", kind, args.Key)
}

func (in KeyInput) Write(w io.Writer, prepare func() error, schedule func()) (bool, error) {
	if in.Action == "release" {
		return true, nil
	}
	text := in.Bytes()
	if text == "" {
		return false, nil
	}
	if err := prepare(); err != nil {
		return true, err
	}
	return true, WriteKey(w, text, schedule)
}

func WriteKey(w io.Writer, text string, schedule func()) error {
	_, err := io.WriteString(w, text)
	schedule()
	return err
}

func WriteMouse(w io.Writer, data []byte, schedule func()) error {
	if len(data) == 0 {
		return nil
	}
	_, err := w.Write(data)
	schedule()
	return err
}

func (t Emulator) PrepareKey(in KeyInput) (string, error) {
	text, err := t.EncodeKey(in)
	if err == nil && text != "" {
		t.ClearSelection()
		err = t.resetInputViewport()
	}
	return text, err
}

func WritePaste(w io.Writer, text string, prepare func() (bool, error), schedule func()) error {
	if text == "" {
		return nil
	}
	bracketed, err := prepare()
	if err != nil {
		return err
	}
	_, err = io.WriteString(w, PasteText(text, bracketed))
	schedule()
	return err
}

func WriteFocus(w io.Writer, action string, prepare func(bool) (bool, bool), schedule func()) error {
	if action != "in" && action != "out" {
		return nil
	}
	focused := action == "in"
	changed, enabled := prepare(focused)
	if !changed {
		return nil
	}
	schedule()
	report := FocusReport(focused, enabled)
	if report == "" {
		return nil
	}
	_, err := io.WriteString(w, report)
	return err
}

type KeyInput struct {
	Text      string `json:"text"`
	Key       string `json:"key"`
	Mods      string `json:"mods"`
	Consumed  string `json:"consumed_mods"`
	Codepoint int32  `json:"unshifted_codepoint"`
	Composing bool   `json:"composing"`
	Action    string `json:"action"`
}

func (in KeyInput) Bytes() string {
	if in.Action == "release" {
		return ""
	}
	if in.Key == "enter" {
		return "\r"
	}
	key := strings.TrimPrefix(in.Key, "key_")
	if in.Mods == "ctrl" && len(key) == 1 && key[0] >= 'a' && key[0] <= 'z' {
		return string(rune(key[0] - 'a' + 1))
	}
	return in.Text
}

func PasteText(text string, bracketed bool) string {
	text = strings.Map(func(r rune) rune {
		switch r {
		case '\t', '\n', '\r':
			return r
		default:
			if unicode.IsControl(r) {
				return ' '
			}
			return r
		}
	}, text)
	if bracketed {
		return "\x1b[200~" + text + "\x1b[201~"
	}
	return strings.NewReplacer("\r\n", "\r", "\n", "\r").Replace(text)
}

func FocusReport(focused, enabled bool) string {
	if !enabled {
		return ""
	}
	if focused {
		return "\x1b[I"
	}
	return "\x1b[O"
}
