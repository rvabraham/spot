//go:build ghostty && cgo

package terminal

/*
#include <ghostty/vt.h>
#include <stdlib.h>
*/
import "C"

import (
	"fmt"
	"strings"
	"unicode/utf8"
	"unsafe"
)

func (t Emulator) EncodeKey(in KeyInput) (string, error) {
	if t.handle == nil {
		return in.Bytes(), nil
	}
	if status := C.ghostty_key_encoder_set_from_terminal(t.key, t.handle); status != C.GHOSTTY_SUCCESS {
		return "", fmt.Errorf("ghostty key mode: status %d", status)
	}
	optionAsAlt := C.GhosttyOptionAsAlt(C.GHOSTTY_OPTION_AS_ALT_TRUE)
	if status := C.ghostty_key_encoder_set(t.key, C.GHOSTTY_KEY_ENCODER_OPT_MACOS_OPTION_AS_ALT, unsafe.Pointer(&optionAsAlt)); status != C.GHOSTTY_SUCCESS {
		return "", fmt.Errorf("ghostty option-as-alt: status %d", status)
	}
	var event C.GhosttyKeyEvent
	if status := C.ghostty_key_event_new(nil, &event); status != C.GHOSTTY_SUCCESS {
		return "", fmt.Errorf("ghostty key event: status %d", status)
	}
	var utf8Bytes unsafe.Pointer
	defer func() { C.free(utf8Bytes) }()
	defer C.ghostty_key_event_free(event)
	action := C.GhosttyKeyAction(C.GHOSTTY_KEY_ACTION_PRESS)
	switch in.Action {
	case "release":
		action = C.GHOSTTY_KEY_ACTION_RELEASE
	case "repeat":
		action = C.GHOSTTY_KEY_ACTION_REPEAT
	}
	key := strings.ToLower(in.Key)
	if len(key) == 1 && key[0] >= 'a' && key[0] <= 'z' {
		key = "key_" + key
	}
	if in.Codepoint == 0 && len(key) == 5 && strings.HasPrefix(key, "key_") && key[4] >= 'a' && key[4] <= 'z' {
		in.Codepoint = int32(key[4])
	}
	C.ghostty_key_event_set_action(event, action)
	C.ghostty_key_event_set_key(event, ghosttyKeys[key])
	mods, consumed := ghosttyKeyMods(in.Mods), ghosttyKeyMods(in.Consumed)
	if in.Text != "" && consumed&C.GHOSTTY_MODS_ALT != 0 {
		mods &^= C.GHOSTTY_MODS_ALT | C.GHOSTTY_MODS_ALT_SIDE
		consumed &^= C.GHOSTTY_MODS_ALT | C.GHOSTTY_MODS_ALT_SIDE
	}
	C.ghostty_key_event_set_mods(event, mods)
	C.ghostty_key_event_set_consumed_mods(event, consumed)
	C.ghostty_key_event_set_composing(event, C.bool(in.Composing))
	if utf8.ValidRune(rune(in.Codepoint)) {
		C.ghostty_key_event_set_unshifted_codepoint(event, C.uint32_t(in.Codepoint))
	}
	if in.Text != "" {
		utf8Bytes = C.CBytes([]byte(in.Text))
		from := (*C.uint8_t)(utf8Bytes)
		if status := C.ghostty_key_event_set_utf8(event, C.GhosttyString{ptr: from, len: C.size_t(len(in.Text))}); status != C.GHOSTTY_SUCCESS {
			return "", fmt.Errorf("ghostty key text: status %d", status)
		}
	}
	var buffer [128]byte
	data := buffer[:]
	var size C.size_t
	status := C.ghostty_key_encoder_encode(t.key, event, (*C.uint8_t)(unsafe.Pointer(&data[0])), C.size_t(len(data)), &size)
	if status == C.GHOSTTY_OUT_OF_SPACE && size > C.size_t(len(data)) {
		data = make([]byte, int(size))
		status = C.ghostty_key_encoder_encode(t.key, event, (*C.uint8_t)(unsafe.Pointer(&data[0])), size, &size)
	}
	if status != C.GHOSTTY_SUCCESS {
		return "", fmt.Errorf("ghostty key encode: status %d", status)
	}
	return string(data[:int(size)]), nil
}

func (t Emulator) resetInputViewport() error {
	if t.handle == nil {
		return nil
	}
	var active C.bool
	if status := C.ghostty_terminal_get(t.handle, C.GHOSTTY_TERMINAL_DATA_VIEWPORT_ACTIVE, unsafe.Pointer(&active)); status != C.GHOSTTY_SUCCESS {
		return fmt.Errorf("ghostty viewport: status %d", status)
	}
	if !active {
		scroll := C.GhosttyTerminalScrollViewport{tag: C.GHOSTTY_TERMINAL_SCROLL_VIEWPORT_BOTTOM}
		if status := C.ghostty_terminal_scroll_viewport(t.handle, scroll); status != C.GHOSTTY_SUCCESS {
			return fmt.Errorf("ghostty scroll: status %d", status)
		}
	}
	return nil
}

func ghosttyKeyMods(text string) C.GhosttyMods {
	var mods C.GhosttyMods
	for _, name := range strings.Split(text, "+") {
		switch name {
		case "shift":
			mods |= C.GHOSTTY_MODS_SHIFT
		case "ctrl":
			mods |= C.GHOSTTY_MODS_CTRL
		case "alt":
			mods |= C.GHOSTTY_MODS_ALT
		case "super":
			mods |= C.GHOSTTY_MODS_SUPER
		case "caps_lock":
			mods |= C.GHOSTTY_MODS_CAPS_LOCK
		case "num_lock":
			mods |= C.GHOSTTY_MODS_NUM_LOCK
		case "shift_side":
			mods |= C.GHOSTTY_MODS_SHIFT_SIDE
		case "ctrl_side":
			mods |= C.GHOSTTY_MODS_CTRL_SIDE
		case "alt_side":
			mods |= C.GHOSTTY_MODS_ALT_SIDE
		case "super_side":
			mods |= C.GHOSTTY_MODS_SUPER_SIDE
		}
	}
	return mods
}

var ghosttyKeys = map[string]C.GhosttyKey{
	"backquote":              C.GHOSTTY_KEY_BACKQUOTE,
	"backslash":              C.GHOSTTY_KEY_BACKSLASH,
	"bracket_left":           C.GHOSTTY_KEY_BRACKET_LEFT,
	"bracket_right":          C.GHOSTTY_KEY_BRACKET_RIGHT,
	"comma":                  C.GHOSTTY_KEY_COMMA,
	"digit_0":                C.GHOSTTY_KEY_DIGIT_0,
	"digit_1":                C.GHOSTTY_KEY_DIGIT_1,
	"digit_2":                C.GHOSTTY_KEY_DIGIT_2,
	"digit_3":                C.GHOSTTY_KEY_DIGIT_3,
	"digit_4":                C.GHOSTTY_KEY_DIGIT_4,
	"digit_5":                C.GHOSTTY_KEY_DIGIT_5,
	"digit_6":                C.GHOSTTY_KEY_DIGIT_6,
	"digit_7":                C.GHOSTTY_KEY_DIGIT_7,
	"digit_8":                C.GHOSTTY_KEY_DIGIT_8,
	"digit_9":                C.GHOSTTY_KEY_DIGIT_9,
	"equal":                  C.GHOSTTY_KEY_EQUAL,
	"intl_backslash":         C.GHOSTTY_KEY_INTL_BACKSLASH,
	"intl_ro":                C.GHOSTTY_KEY_INTL_RO,
	"intl_yen":               C.GHOSTTY_KEY_INTL_YEN,
	"key_a":                  C.GHOSTTY_KEY_A,
	"key_b":                  C.GHOSTTY_KEY_B,
	"key_c":                  C.GHOSTTY_KEY_C,
	"key_d":                  C.GHOSTTY_KEY_D,
	"key_e":                  C.GHOSTTY_KEY_E,
	"key_f":                  C.GHOSTTY_KEY_F,
	"key_g":                  C.GHOSTTY_KEY_G,
	"key_h":                  C.GHOSTTY_KEY_H,
	"key_i":                  C.GHOSTTY_KEY_I,
	"key_j":                  C.GHOSTTY_KEY_J,
	"key_k":                  C.GHOSTTY_KEY_K,
	"key_l":                  C.GHOSTTY_KEY_L,
	"key_m":                  C.GHOSTTY_KEY_M,
	"key_n":                  C.GHOSTTY_KEY_N,
	"key_o":                  C.GHOSTTY_KEY_O,
	"key_p":                  C.GHOSTTY_KEY_P,
	"key_q":                  C.GHOSTTY_KEY_Q,
	"key_r":                  C.GHOSTTY_KEY_R,
	"key_s":                  C.GHOSTTY_KEY_S,
	"key_t":                  C.GHOSTTY_KEY_T,
	"key_u":                  C.GHOSTTY_KEY_U,
	"key_v":                  C.GHOSTTY_KEY_V,
	"key_w":                  C.GHOSTTY_KEY_W,
	"key_x":                  C.GHOSTTY_KEY_X,
	"key_y":                  C.GHOSTTY_KEY_Y,
	"key_z":                  C.GHOSTTY_KEY_Z,
	"minus":                  C.GHOSTTY_KEY_MINUS,
	"period":                 C.GHOSTTY_KEY_PERIOD,
	"quote":                  C.GHOSTTY_KEY_QUOTE,
	"semicolon":              C.GHOSTTY_KEY_SEMICOLON,
	"slash":                  C.GHOSTTY_KEY_SLASH,
	"alt_left":               C.GHOSTTY_KEY_ALT_LEFT,
	"alt_right":              C.GHOSTTY_KEY_ALT_RIGHT,
	"backspace":              C.GHOSTTY_KEY_BACKSPACE,
	"caps_lock":              C.GHOSTTY_KEY_CAPS_LOCK,
	"context_menu":           C.GHOSTTY_KEY_CONTEXT_MENU,
	"control_left":           C.GHOSTTY_KEY_CONTROL_LEFT,
	"control_right":          C.GHOSTTY_KEY_CONTROL_RIGHT,
	"enter":                  C.GHOSTTY_KEY_ENTER,
	"meta_left":              C.GHOSTTY_KEY_META_LEFT,
	"meta_right":             C.GHOSTTY_KEY_META_RIGHT,
	"shift_left":             C.GHOSTTY_KEY_SHIFT_LEFT,
	"shift_right":            C.GHOSTTY_KEY_SHIFT_RIGHT,
	"space":                  C.GHOSTTY_KEY_SPACE,
	"tab":                    C.GHOSTTY_KEY_TAB,
	"convert":                C.GHOSTTY_KEY_CONVERT,
	"kana_mode":              C.GHOSTTY_KEY_KANA_MODE,
	"non_convert":            C.GHOSTTY_KEY_NON_CONVERT,
	"delete":                 C.GHOSTTY_KEY_DELETE,
	"end":                    C.GHOSTTY_KEY_END,
	"help":                   C.GHOSTTY_KEY_HELP,
	"home":                   C.GHOSTTY_KEY_HOME,
	"insert":                 C.GHOSTTY_KEY_INSERT,
	"page_down":              C.GHOSTTY_KEY_PAGE_DOWN,
	"page_up":                C.GHOSTTY_KEY_PAGE_UP,
	"arrow_down":             C.GHOSTTY_KEY_ARROW_DOWN,
	"arrow_left":             C.GHOSTTY_KEY_ARROW_LEFT,
	"arrow_right":            C.GHOSTTY_KEY_ARROW_RIGHT,
	"arrow_up":               C.GHOSTTY_KEY_ARROW_UP,
	"num_lock":               C.GHOSTTY_KEY_NUM_LOCK,
	"numpad_0":               C.GHOSTTY_KEY_NUMPAD_0,
	"numpad_1":               C.GHOSTTY_KEY_NUMPAD_1,
	"numpad_2":               C.GHOSTTY_KEY_NUMPAD_2,
	"numpad_3":               C.GHOSTTY_KEY_NUMPAD_3,
	"numpad_4":               C.GHOSTTY_KEY_NUMPAD_4,
	"numpad_5":               C.GHOSTTY_KEY_NUMPAD_5,
	"numpad_6":               C.GHOSTTY_KEY_NUMPAD_6,
	"numpad_7":               C.GHOSTTY_KEY_NUMPAD_7,
	"numpad_8":               C.GHOSTTY_KEY_NUMPAD_8,
	"numpad_9":               C.GHOSTTY_KEY_NUMPAD_9,
	"numpad_add":             C.GHOSTTY_KEY_NUMPAD_ADD,
	"numpad_backspace":       C.GHOSTTY_KEY_NUMPAD_BACKSPACE,
	"numpad_clear":           C.GHOSTTY_KEY_NUMPAD_CLEAR,
	"numpad_clear_entry":     C.GHOSTTY_KEY_NUMPAD_CLEAR_ENTRY,
	"numpad_comma":           C.GHOSTTY_KEY_NUMPAD_COMMA,
	"numpad_decimal":         C.GHOSTTY_KEY_NUMPAD_DECIMAL,
	"numpad_divide":          C.GHOSTTY_KEY_NUMPAD_DIVIDE,
	"numpad_enter":           C.GHOSTTY_KEY_NUMPAD_ENTER,
	"numpad_equal":           C.GHOSTTY_KEY_NUMPAD_EQUAL,
	"numpad_memory_add":      C.GHOSTTY_KEY_NUMPAD_MEMORY_ADD,
	"numpad_memory_clear":    C.GHOSTTY_KEY_NUMPAD_MEMORY_CLEAR,
	"numpad_memory_recall":   C.GHOSTTY_KEY_NUMPAD_MEMORY_RECALL,
	"numpad_memory_store":    C.GHOSTTY_KEY_NUMPAD_MEMORY_STORE,
	"numpad_memory_subtract": C.GHOSTTY_KEY_NUMPAD_MEMORY_SUBTRACT,
	"numpad_multiply":        C.GHOSTTY_KEY_NUMPAD_MULTIPLY,
	"numpad_paren_left":      C.GHOSTTY_KEY_NUMPAD_PAREN_LEFT,
	"numpad_paren_right":     C.GHOSTTY_KEY_NUMPAD_PAREN_RIGHT,
	"numpad_subtract":        C.GHOSTTY_KEY_NUMPAD_SUBTRACT,
	"numpad_separator":       C.GHOSTTY_KEY_NUMPAD_SEPARATOR,
	"numpad_up":              C.GHOSTTY_KEY_NUMPAD_UP,
	"numpad_down":            C.GHOSTTY_KEY_NUMPAD_DOWN,
	"numpad_right":           C.GHOSTTY_KEY_NUMPAD_RIGHT,
	"numpad_left":            C.GHOSTTY_KEY_NUMPAD_LEFT,
	"numpad_begin":           C.GHOSTTY_KEY_NUMPAD_BEGIN,
	"numpad_home":            C.GHOSTTY_KEY_NUMPAD_HOME,
	"numpad_end":             C.GHOSTTY_KEY_NUMPAD_END,
	"numpad_insert":          C.GHOSTTY_KEY_NUMPAD_INSERT,
	"numpad_delete":          C.GHOSTTY_KEY_NUMPAD_DELETE,
	"numpad_page_up":         C.GHOSTTY_KEY_NUMPAD_PAGE_UP,
	"numpad_page_down":       C.GHOSTTY_KEY_NUMPAD_PAGE_DOWN,
	"escape":                 C.GHOSTTY_KEY_ESCAPE,
	"f1":                     C.GHOSTTY_KEY_F1,
	"f2":                     C.GHOSTTY_KEY_F2,
	"f3":                     C.GHOSTTY_KEY_F3,
	"f4":                     C.GHOSTTY_KEY_F4,
	"f5":                     C.GHOSTTY_KEY_F5,
	"f6":                     C.GHOSTTY_KEY_F6,
	"f7":                     C.GHOSTTY_KEY_F7,
	"f8":                     C.GHOSTTY_KEY_F8,
	"f9":                     C.GHOSTTY_KEY_F9,
	"f10":                    C.GHOSTTY_KEY_F10,
	"f11":                    C.GHOSTTY_KEY_F11,
	"f12":                    C.GHOSTTY_KEY_F12,
	"f13":                    C.GHOSTTY_KEY_F13,
	"f14":                    C.GHOSTTY_KEY_F14,
	"f15":                    C.GHOSTTY_KEY_F15,
	"f16":                    C.GHOSTTY_KEY_F16,
	"f17":                    C.GHOSTTY_KEY_F17,
	"f18":                    C.GHOSTTY_KEY_F18,
	"f19":                    C.GHOSTTY_KEY_F19,
	"f20":                    C.GHOSTTY_KEY_F20,
	"f21":                    C.GHOSTTY_KEY_F21,
	"f22":                    C.GHOSTTY_KEY_F22,
	"f23":                    C.GHOSTTY_KEY_F23,
	"f24":                    C.GHOSTTY_KEY_F24,
	"f25":                    C.GHOSTTY_KEY_F25,
	"fn":                     C.GHOSTTY_KEY_FN,
	"fn_lock":                C.GHOSTTY_KEY_FN_LOCK,
	"print_screen":           C.GHOSTTY_KEY_PRINT_SCREEN,
	"scroll_lock":            C.GHOSTTY_KEY_SCROLL_LOCK,
	"pause":                  C.GHOSTTY_KEY_PAUSE,
	"browser_back":           C.GHOSTTY_KEY_BROWSER_BACK,
	"browser_favorites":      C.GHOSTTY_KEY_BROWSER_FAVORITES,
	"browser_forward":        C.GHOSTTY_KEY_BROWSER_FORWARD,
	"browser_home":           C.GHOSTTY_KEY_BROWSER_HOME,
	"browser_refresh":        C.GHOSTTY_KEY_BROWSER_REFRESH,
	"browser_search":         C.GHOSTTY_KEY_BROWSER_SEARCH,
	"browser_stop":           C.GHOSTTY_KEY_BROWSER_STOP,
	"eject":                  C.GHOSTTY_KEY_EJECT,
	"launch_app_1":           C.GHOSTTY_KEY_LAUNCH_APP_1,
	"launch_app_2":           C.GHOSTTY_KEY_LAUNCH_APP_2,
	"launch_mail":            C.GHOSTTY_KEY_LAUNCH_MAIL,
	"media_play_pause":       C.GHOSTTY_KEY_MEDIA_PLAY_PAUSE,
	"media_select":           C.GHOSTTY_KEY_MEDIA_SELECT,
	"media_stop":             C.GHOSTTY_KEY_MEDIA_STOP,
	"media_track_next":       C.GHOSTTY_KEY_MEDIA_TRACK_NEXT,
	"media_track_previous":   C.GHOSTTY_KEY_MEDIA_TRACK_PREVIOUS,
	"power":                  C.GHOSTTY_KEY_POWER,
	"sleep":                  C.GHOSTTY_KEY_SLEEP,
	"audio_volume_down":      C.GHOSTTY_KEY_AUDIO_VOLUME_DOWN,
	"audio_volume_mute":      C.GHOSTTY_KEY_AUDIO_VOLUME_MUTE,
	"audio_volume_up":        C.GHOSTTY_KEY_AUDIO_VOLUME_UP,
	"wake_up":                C.GHOSTTY_KEY_WAKE_UP,
	"copy":                   C.GHOSTTY_KEY_COPY,
	"cut":                    C.GHOSTTY_KEY_CUT,
	"paste":                  C.GHOSTTY_KEY_PASTE,
}
