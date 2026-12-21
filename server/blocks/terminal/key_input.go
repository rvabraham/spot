package terminal

import (
	"fmt"
	"slices"
	"strconv"
	"strings"
)

func ParseKeyInput(arg string) (KeyInput, error) {
	var key KeyInput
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
