package cli

import (
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/spf13/cobra"
)

type sendKey struct {
	Key       string `json:"key"`
	Mods      string `json:"mods"`
	Consumed  string `json:"consumed_mods"`
	Text      string `json:"text"`
	Codepoint rune   `json:"unshifted_codepoint"`
	Composing bool   `json:"composing"`
	Action    string `json:"action"`
}

func (t *endpoint) newBlockSendKeyCommand() *cobra.Command {
	var sel blockSelection
	var action string
	cmd := &cobra.Command{Use: "send-key KEY...", Args: cobra.MinimumNArgs(1), RunE: func(cmd *cobra.Command, args []string) error {
		actions, err := parseSendKeyAction(action)
		if err != nil {
			return err
		}
		keys := make([]sendKey, 0, len(args))
		for _, arg := range args {
			key, err := parseSendKey(arg)
			if err != nil {
				return err
			}
			keys = append(keys, key)
		}
		call, done, err := sel.terminalCall(t, cmd)
		if err != nil {
			return err
		}
		defer done()
		return blockSendKeys(call, keys, actions)
	}}
	sel.flags(cmd)
	cmd.Flags().StringVar(&action, "action", "", "send one action: press, release or repeat")
	return cmd
}

func parseSendKeyAction(value string) ([]string, error) {
	switch value {
	case "":
		return []string{"press", "release"}, nil
	case "press", "release", "repeat":
		return []string{value}, nil
	default:
		return nil, fmt.Errorf("invalid key action %q", value)
	}
}

func blockSendKeys(call func(string, any, any) error, keys []sendKey, actions []string) error {
	for _, key := range keys {
		for _, action := range actions {
			key.Action = action
			if err := sendKeyEvent(call, key); err != nil {
				return err
			}
		}
	}
	return nil
}

func sendKeyEvent(call func(string, any, any) error, key sendKey) error {
	return call("block.event", map[string]any{"type": "key", "payload": key}, nil)
}

// ? Only common logical and US physical keys are reconstructed.
func parseSendKey(arg string) (sendKey, error) {
	var key sendKey
	parts := strings.Split(strings.ToLower(arg), "+")
	mods := map[string]bool{}
	for _, m := range parts[:len(parts)-1] {
		switch m {
		case "cmd", "meta":
			m = "super"
		case "option":
			m = "alt"
		case "control":
			m = "ctrl"
		}
		if !slices.Contains([]string{"shift", "ctrl", "alt", "super"}, m) || mods[m] {
			return key, fmt.Errorf("invalid modifier in %q", arg)
		}
		mods[m] = true
	}
	var ordered []string
	for _, m := range []string{"shift", "ctrl", "alt", "super"} {
		if mods[m] {
			ordered = append(ordered, m)
		}
	}
	key.Mods = strings.Join(ordered, "+")
	name := parts[len(parts)-1]
	if inner, ok := strings.CutPrefix(name, "["); ok && strings.HasSuffix(inner, "]") {
		name = strings.TrimSuffix(inner, "]")
		if len(name) == 4 && strings.HasPrefix(name, "key") {
			name = name[3:]
		}
		if len(name) == 6 && strings.HasPrefix(name, "digit") {
			name = name[5:]
		}
	}
	plain, shifted := "", ""
	switch {
	case len(name) == 1 && name[0] >= 'a' && name[0] <= 'z':
		key.Key, plain, shifted = "key_"+name, name, strings.ToUpper(name)
	case len(name) == 1 && name[0] >= '0' && name[0] <= '9':
		key.Key, plain, shifted = "digit_"+name, name, string(")!@#$%^&*("[name[0]-'0'])
	default:
		switch name {
		case "up", "down", "left", "right":
			key.Key = "arrow_" + name
		case "arrowup", "arrowdown", "arrowleft", "arrowright":
			key.Key = "arrow_" + strings.TrimPrefix(name, "arrow")
		case "enter", "tab", "escape", "backspace", "delete", "home", "end", "insert":
			key.Key = name
		case "pageup":
			key.Key = "page_up"
		case "pagedown":
			key.Key = "page_down"
		case "space":
			key.Key, plain, shifted = "space", " ", " "
		case "slash", "/":
			key.Key, plain, shifted = "slash", "/", "?"
		case "esc":
			key.Key = "escape"
		default:
			if n, err := strconv.Atoi(strings.TrimPrefix(name, "f")); strings.HasPrefix(name, "f") && err == nil && n >= 1 && n <= 24 {
				key.Key = name
			}
		}
	}
	if key.Key == "" {
		return key, fmt.Errorf("unknown key %q", arg)
	}
	if plain != "" {
		key.Codepoint = rune(plain[0])
		if !mods["ctrl"] && !mods["alt"] && !mods["super"] {
			key.Text = plain
			if mods["shift"] {
				key.Text = shifted
				if shifted != plain {
					key.Consumed = "shift"
				}
			}
		}
	}
	return key, nil
}
