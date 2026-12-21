//go:build ghostty && cgo

package terminal

/*
#cgo pkg-config: libghostty-vt
#include <ghostty/vt.h>
static GhosttyResult decode_snapshot(const uint8_t *data, size_t len, GhosttyTerminal *out) {
	GhosttySnapshotDecoder decoder = NULL;
	GhosttyResult result = ghostty_snapshot_decoder_new_buf(NULL, &decoder, data, len);
	if (result != GHOSTTY_SUCCESS) return result;
	size_t continuation = 64 << 10;
	bool retain = true;
	result = ghostty_snapshot_decoder_set(decoder, GHOSTTY_SNAPSHOT_DECODER_OPT_MAX_CONTINUATION_BYTES, &continuation);
	if (result == GHOSTTY_SUCCESS)
		result = ghostty_snapshot_decoder_set(decoder, GHOSTTY_SNAPSHOT_DECODER_OPT_RETAIN_CONTINUATION, &retain);
	if (result == GHOSTTY_SUCCESS)
		result = ghostty_snapshot_decoder_decode(decoder, out);
	if (result == GHOSTTY_SUCCESS) {
		size_t used = 0;
		result = ghostty_snapshot_decoder_get(decoder, GHOSTTY_SNAPSHOT_DECODER_DATA_SOURCE_OFFSET, &used);
		if (result == GHOSTTY_SUCCESS && used != len) result = GHOSTTY_INVALID_VALUE;
		if (result != GHOSTTY_SUCCESS) {
			ghostty_terminal_free(*out);
			*out = NULL;
		}
	}
	ghostty_snapshot_decoder_free(decoder);
	return result;
}
static GhosttyResult scroll_viewport(GhosttyTerminal terminal, intptr_t rows) {
	GhosttyTerminalScrollViewport scroll = {
		.tag = GHOSTTY_TERMINAL_SCROLL_VIEWPORT_DELTA,
		.value.delta = rows,
	};
	return ghostty_terminal_scroll_viewport(terminal, scroll);
}
static uint8_t write_stop_byte(const GhosttyTerminalWriteStop *stop) {
	return stop->byte;
}
*/
import "C"

import (
	"fmt"
	"time"
	"unsafe"

	"github.com/rvabraham/spot/server/blocks/terminal/internal/mux"
)

type Emulator struct {
	handle    C.GhosttyTerminal
	key       C.GhosttyKeyEncoder
	mouse     C.GhosttyMouseEncoder
	selection C.GhosttySelectionGesture
}

var gestureClock = time.Now()

func NewEmulator(columns, rows int) (Emulator, error) {
	var t Emulator
	status := C.ghostty_terminal_new(nil, &t.handle, C.uint16_t(columns), C.uint16_t(rows))
	if status != 0 {
		return t, fmt.Errorf("ghostty terminal: status %d", status)
	}
	limit := C.size_t(64 << 10)
	if status := C.ghostty_terminal_set(t.handle, C.GHOSTTY_TERMINAL_OPT_CONTINUATION_MAX_BYTES, unsafe.Pointer(&limit)); status != 0 {
		t.Close()
		return Emulator{}, fmt.Errorf("ghostty continuation: status %d", status)
	}
	return t.withInput()
}

func (t Emulator) withInput() (Emulator, error) {
	if status := C.ghostty_key_encoder_new(nil, &t.key); status != C.GHOSTTY_SUCCESS {
		t.Close()
		return Emulator{}, fmt.Errorf("ghostty key encoder: status %d", status)
	}
	if status := C.ghostty_mouse_encoder_new(nil, &t.mouse); status != C.GHOSTTY_SUCCESS {
		t.Close()
		return Emulator{}, fmt.Errorf("ghostty mouse encoder: status %d", status)
	}
	track := C.bool(true)
	C.ghostty_mouse_encoder_set(t.mouse, C.GHOSTTY_MOUSE_ENCODER_OPT_TRACK_LAST_CELL, unsafe.Pointer(&track))
	if status := C.ghostty_selection_gesture_new(nil, &t.selection); status != C.GHOSTTY_SUCCESS {
		t.Close()
		return Emulator{}, fmt.Errorf("ghostty selection gesture: status %d", status)
	}
	return t, nil
}

func RestoreEmulator(data []byte) (Emulator, error) {
	var t Emulator
	if status := C.decode_snapshot((*C.uint8_t)(unsafe.Pointer(unsafe.SliceData(data))), C.size_t(len(data)), &t.handle); status != C.GHOSTTY_SUCCESS {
		return t, fmt.Errorf("ghostty restore: status %d", status)
	}
	return t.withInput()
}

func (t Emulator) Grid() (int, int) {
	var cols, rows C.uint16_t
	C.ghostty_terminal_get(t.handle, C.GHOSTTY_TERMINAL_DATA_COLS, unsafe.Pointer(&cols))
	C.ghostty_terminal_get(t.handle, C.GHOSTTY_TERMINAL_DATA_ROWS, unsafe.Pointer(&rows))
	return int(cols), int(rows)
}

func (t Emulator) Close() {
	C.ghostty_selection_gesture_free(t.selection, t.handle)
	if t.key != nil {
		C.ghostty_key_encoder_free(t.key)
	}
	if t.mouse != nil {
		C.ghostty_mouse_encoder_free(t.mouse)
	}
	C.ghostty_terminal_free(t.handle)
}

func (t Emulator) ClearSelection() {
	if t.handle == nil {
		return
	}
	C.ghostty_selection_gesture_reset(t.selection, t.handle)
	C.ghostty_terminal_set(t.handle, C.GHOSTTY_TERMINAL_OPT_SELECTION, nil)
}

func (t Emulator) Select(in MouseEvent, columns, rows, width, height int) (string, error) {
	if t.handle == nil || in.Button != "left" && (in.Action != "motion" || !in.Buttons["left"]) {
		return "", nil
	}
	kind := C.GhosttySelectionGestureEventType(C.GHOSTTY_SELECTION_GESTURE_EVENT_TYPE_PRESS)
	switch in.Action {
	case "press":
		C.ghostty_terminal_set(t.handle, C.GHOSTTY_TERMINAL_OPT_SELECTION, nil)
	case "release":
		kind = C.GHOSTTY_SELECTION_GESTURE_EVENT_TYPE_RELEASE
	case "motion":
		kind = C.GHOSTTY_SELECTION_GESTURE_EVENT_TYPE_DRAG
	}
	var event C.GhosttySelectionGestureEvent
	if status := C.ghostty_selection_gesture_event_new(nil, &event, kind); status != C.GHOSTTY_SUCCESS {
		return "", fmt.Errorf("ghostty selection event: status %d", status)
	}
	defer C.ghostty_selection_gesture_event_free(event)
	var point C.GhosttyPoint
	point.tag = C.GHOSTTY_POINT_TAG_VIEWPORT
	*(*C.GhosttyPointCoordinate)(unsafe.Pointer(&point.value)) = C.GhosttyPointCoordinate{
		x: C.uint16_t(max(0, min(in.X, columns-1))), y: C.uint32_t(max(0, min(in.Y, rows-1))),
	}
	var ref C.GhosttyGridRef
	if C.ghostty_terminal_grid_ref(t.handle, point, &ref) == C.GHOSTTY_SUCCESS {
		C.ghostty_selection_gesture_event_set(event, C.GHOSTTY_SELECTION_GESTURE_EVENT_OPT_REF, unsafe.Pointer(&ref))
	}
	if in.Action != "release" {
		p := in.SurfacePosition(width, height)
		position := C.GhosttySurfacePosition{x: C.double(p.X), y: C.double(p.Y)}
		C.ghostty_selection_gesture_event_set(event, C.GHOSTTY_SELECTION_GESTURE_EVENT_OPT_POSITION, unsafe.Pointer(&position))
	}
	if in.Action == "press" {
		now := C.uint64_t(time.Since(gestureClock))
		C.ghostty_selection_gesture_event_set(event, C.GHOSTTY_SELECTION_GESTURE_EVENT_OPT_TIME_NS, unsafe.Pointer(&now))
	}
	if in.Action == "motion" {
		geometry := C.GhosttySelectionGestureGeometry{columns: C.uint32_t(columns), cell_width: C.uint32_t(width), screen_height: C.uint32_t(int64(rows) * int64(height))}
		C.ghostty_selection_gesture_event_set(event, C.GHOSTTY_SELECTION_GESTURE_EVENT_OPT_GEOMETRY, unsafe.Pointer(&geometry))
	}
	var selection C.GhosttySelection
	switch status := C.ghostty_selection_gesture_event(t.selection, t.handle, event, &selection); status {
	case C.GHOSTTY_SUCCESS:
		C.ghostty_terminal_set(t.handle, C.GHOSTTY_TERMINAL_OPT_SELECTION, unsafe.Pointer(&selection))
	case C.GHOSTTY_NO_VALUE:
	default:
		return "", fmt.Errorf("ghostty selection: status %d", status)
	}
	if in.Action == "release" {
		return t.releaseSelection()
	}
	return "", nil
}

func (t Emulator) releaseSelection() (string, error) {
	var dragged C.bool
	var clicks C.uint8_t
	C.ghostty_selection_gesture_get(t.selection, t.handle, C.GHOSTTY_SELECTION_GESTURE_DATA_DRAGGED, unsafe.Pointer(&dragged))
	C.ghostty_selection_gesture_get(t.selection, t.handle, C.GHOSTTY_SELECTION_GESTURE_DATA_CLICK_COUNT, unsafe.Pointer(&clicks))
	if !bool(dragged) && clicks < 2 {
		C.ghostty_terminal_set(t.handle, C.GHOSTTY_TERMINAL_OPT_SELECTION, nil)
		return "", nil
	}
	return t.selectedText()
}

func (t Emulator) HasSelectionGesture() bool {
	if t.handle == nil {
		return false
	}
	var selection C.GhosttySelection
	if C.ghostty_terminal_get(t.handle, C.GHOSTTY_TERMINAL_DATA_SELECTION, unsafe.Pointer(&selection)) == C.GHOSTTY_SUCCESS {
		return true
	}
	var anchor C.GhosttyGridRef
	return C.ghostty_selection_gesture_get(t.selection, t.handle, C.GHOSTTY_SELECTION_GESTURE_DATA_ANCHOR, unsafe.Pointer(&anchor)) == C.GHOSTTY_SUCCESS
}

func (t Emulator) HyperlinkAt(x, y int) string {
	if t.handle == nil || x < 0 || x > 65535 || y < 0 || int64(y) > 1<<32-1 {
		return ""
	}
	var point C.GhosttyPoint
	point.tag = C.GHOSTTY_POINT_TAG_VIEWPORT
	*(*C.GhosttyPointCoordinate)(unsafe.Pointer(&point.value)) = C.GhosttyPointCoordinate{x: C.uint16_t(x), y: C.uint32_t(y)}
	var ref C.GhosttyGridRef
	if C.ghostty_terminal_grid_ref(t.handle, point, &ref) != C.GHOSTTY_SUCCESS {
		return ""
	}
	var n C.size_t
	if C.ghostty_grid_ref_hyperlink_uri(&ref, nil, 0, &n) != C.GHOSTTY_OUT_OF_SPACE || n == 0 || n > 64<<10 {
		return ""
	}
	buf := make([]byte, int(n))
	if C.ghostty_grid_ref_hyperlink_uri(&ref, (*C.uint8_t)(unsafe.Pointer(&buf[0])), n, &n) != C.GHOSTTY_SUCCESS {
		return ""
	}
	return string(buf[:int(n)])
}

func (t Emulator) selectedText() (string, error) {
	var selection C.GhosttySelection
	if C.ghostty_terminal_get(t.handle, C.GHOSTTY_TERMINAL_DATA_SELECTION, unsafe.Pointer(&selection)) != C.GHOSTTY_SUCCESS {
		return "", nil
	}
	var formatter C.GhosttyFormatter
	if status := C.ghostty_formatter_terminal_new(nil, &formatter, t.handle); status != C.GHOSTTY_SUCCESS {
		return "", fmt.Errorf("ghostty selection formatter: status %d", status)
	}
	defer C.ghostty_formatter_free(formatter)
	emit := C.GhosttyFormatterFormat(C.GHOSTTY_FORMATTER_FORMAT_PLAIN)
	unwrap := C.bool(true)
	C.ghostty_formatter_set(formatter, C.GHOSTTY_FORMATTER_OPT_EMIT, unsafe.Pointer(&emit))
	C.ghostty_formatter_set(formatter, C.GHOSTTY_FORMATTER_OPT_UNWRAP, unsafe.Pointer(&unwrap))
	if status := C.ghostty_formatter_set(formatter, C.GHOSTTY_FORMATTER_OPT_SELECTION, unsafe.Pointer(&selection)); status != C.GHOSTTY_SUCCESS {
		return "", fmt.Errorf("ghostty selection formatter option: status %d", status)
	}
	return formatText(formatter)
}

func (t Emulator) MouseTracking() bool {
	return t.Mode(9) || t.Mode(1000) || t.Mode(1002) || t.Mode(1003)
}

func (t Emulator) ScrollViewport(delta int) error {
	if delta != 0 {
		if status := C.scroll_viewport(t.handle, C.intptr_t(delta)); status != C.GHOSTTY_SUCCESS {
			return fmt.Errorf("ghostty scroll: status %d", status)
		}
	}
	return nil
}

func (t Emulator) EncodeMouse(in MouseEvent, columns, rows, width, height int) ([]byte, error) {
	if !t.MouseTracking() {
		return nil, nil
	}
	if status := C.ghostty_mouse_encoder_set_from_terminal(t.mouse, t.handle); status != C.GHOSTTY_SUCCESS {
		return nil, fmt.Errorf("ghostty mouse mode: status %d", status)
	}
	size := C.GhosttyMouseEncoderSize{
		size:          C.size_t(unsafe.Sizeof(C.GhosttyMouseEncoderSize{})),
		screen_width:  C.uint32_t(int64(columns) * int64(width)),
		screen_height: C.uint32_t(int64(rows) * int64(height)),
		cell_width:    C.uint32_t(width), cell_height: C.uint32_t(height),
	}
	if status := C.ghostty_mouse_encoder_set(t.mouse, C.GHOSTTY_MOUSE_ENCODER_OPT_SIZE, unsafe.Pointer(&size)); status != C.GHOSTTY_SUCCESS {
		return nil, fmt.Errorf("ghostty mouse geometry: status %d", status)
	}
	pressed := in.Action == "press"
	button := MouseButton(in.Button)
	for _, name := range []string{"left", "right", "middle"} {
		if in.Buttons[name] {
			pressed = true
			if button == 0 {
				button = MouseButton(name)
			}
		}
	}
	anyPressed := C.bool(pressed)
	C.ghostty_mouse_encoder_set(t.mouse, C.GHOSTTY_MOUSE_ENCODER_OPT_ANY_BUTTON_PRESSED, unsafe.Pointer(&anyPressed))
	var event C.GhosttyMouseEvent
	if status := C.ghostty_mouse_event_new(nil, &event); status != C.GHOSTTY_SUCCESS {
		return nil, fmt.Errorf("ghostty mouse event: status %d", status)
	}
	defer C.ghostty_mouse_event_free(event)
	action := C.GhosttyMouseAction(C.GHOSTTY_MOUSE_ACTION_PRESS)
	switch in.Action {
	case "release":
		action = C.GHOSTTY_MOUSE_ACTION_RELEASE
	case "motion":
		action = C.GHOSTTY_MOUSE_ACTION_MOTION
	}
	C.ghostty_mouse_event_set_action(event, action)
	if button != 0 {
		C.ghostty_mouse_event_set_button(event, C.GhosttyMouseButton(button))
	}
	C.ghostty_mouse_event_set_mods(event, C.GhosttyMods(in.Modifiers()))
	pos := in.SurfacePosition(width, height)
	C.ghostty_mouse_event_set_position(event, C.GhosttyMousePosition{x: C.float(pos.X), y: C.float(pos.Y)})
	var data [128]byte
	var written C.size_t
	if status := C.ghostty_mouse_encoder_encode(t.mouse, event, (*C.uint8_t)(unsafe.Pointer(&data[0])), C.size_t(len(data)), &written); status != C.GHOSTTY_SUCCESS {
		return nil, fmt.Errorf("ghostty mouse encode: status %d", status)
	}
	return data[:int(written)], nil
}

func (t Emulator) Write(p []byte) {
	if t.handle == nil {
		return
	}
	before := t.activeScreen()
	C.ghostty_terminal_vt_write(t.handle, (*C.uint8_t)(unsafe.Pointer(unsafe.SliceData(p))), C.size_t(len(p)))
	t.dropStaleGesture(before)
}

func (t Emulator) dropStaleGesture(before C.GhosttyTerminalScreen) {
	if before != t.activeScreen() {
		C.ghostty_selection_gesture_reset(t.selection, t.handle)
	}
}

func (t Emulator) AtGround() bool {
	var ground C.bool
	return C.ghostty_terminal_get(t.handle, C.GHOSTTY_TERMINAL_DATA_VT_GROUND, unsafe.Pointer(&ground)) == C.GHOSTTY_SUCCESS && bool(ground)
}

func (t Emulator) writeUntil(p []byte, boundaries mux.Boundary) (int, mux.Boundary, byte) {
	stop := C.GhosttyTerminalWriteStop{size: C.sizeof_GhosttyTerminalWriteStop}
	before := t.activeScreen()
	C.ghostty_terminal_vt_write_until(t.handle, (*C.uint8_t)(unsafe.Pointer(unsafe.SliceData(p))), C.size_t(len(p)), C.uint32_t(boundaries), &stop)
	t.dropStaleGesture(before)
	return int(stop.consumed), mux.Boundary(stop.reached), byte(C.write_stop_byte(&stop))
}

func (t *Emulator) Detach() error {
	t.Close()
	*t = Emulator{}
	return nil
}

func (t *Emulator) Restore(p []byte) error {
	emulator, err := RestoreEmulator(p)
	if err == nil {
		*t = emulator
	}
	return err
}

func (t *Emulator) HasKittyPlacements() bool {
	var graphics C.GhosttyKittyGraphics
	if C.ghostty_terminal_get(t.handle, C.GHOSTTY_TERMINAL_DATA_KITTY_GRAPHICS, unsafe.Pointer(&graphics)) != C.GHOSTTY_SUCCESS {
		return false
	}
	var iter C.GhosttyKittyGraphicsPlacementIterator
	if C.ghostty_kitty_graphics_placement_iterator_new(nil, &iter) != C.GHOSTTY_SUCCESS {
		return true
	}
	defer C.ghostty_kitty_graphics_placement_iterator_free(iter)
	return C.ghostty_kitty_graphics_get(graphics, C.GHOSTTY_KITTY_GRAPHICS_DATA_PLACEMENT_ITERATOR, unsafe.Pointer(&iter)) == C.GHOSTTY_SUCCESS &&
		bool(C.ghostty_kitty_graphics_placement_next(iter))
}

func (t *Emulator) hasKittyImage(id uint32) bool {
	var graphics C.GhosttyKittyGraphics
	return C.ghostty_terminal_get(t.handle, C.GHOSTTY_TERMINAL_DATA_KITTY_GRAPHICS, unsafe.Pointer(&graphics)) == C.GHOSTTY_SUCCESS &&
		C.ghostty_kitty_graphics_image(graphics, C.uint32_t(id)) != nil
}

func (t *Emulator) ResidentBytes() uint64 {
	usage := C.GhosttyTerminalMemoryUsage{size: C.sizeof_GhosttyTerminalMemoryUsage}
	if C.ghostty_terminal_get(t.handle, C.GHOSTTY_TERMINAL_DATA_MEMORY_USAGE, unsafe.Pointer(&usage)) != C.GHOSTTY_SUCCESS {
		return 0
	}
	return uint64(usage.primary_resident_bytes + usage.alternate_resident_bytes + usage.primary_image_bytes + usage.alternate_image_bytes)
}

func (t Emulator) compressionActivity() uint64 {
	var activity C.uint64_t
	C.ghostty_terminal_compression_activity(t.handle, &activity)
	return uint64(activity)
}

func (t Emulator) compressScrollback() mux.CompressionResult {
	var result C.GhosttyTerminalCompressionResult
	if C.ghostty_terminal_compress(t.handle, C.GHOSTTY_TERMINAL_COMPRESSION_MODE_INCREMENTAL, &result) == C.GHOSTTY_SUCCESS {
		switch result {
		case C.GHOSTTY_TERMINAL_COMPRESSION_RESULT_PENDING:
			return mux.CompressionPending
		case C.GHOSTTY_TERMINAL_COMPRESSION_RESULT_COMPLETE:
			return mux.CompressionComplete
		}
	}
	return mux.CompressionUnsupported
}

func (t Emulator) activeScreen() C.GhosttyTerminalScreen {
	var screen C.GhosttyTerminalScreen
	C.ghostty_terminal_get(t.handle, C.GHOSTTY_TERMINAL_DATA_ACTIVE_SCREEN, unsafe.Pointer(&screen))
	return screen
}

func (t Emulator) Format(req FormatReq) (string, bool, error) {
	if t.handle == nil || req.Format == "" || req.Format == "text" {
		return "", false, nil
	}
	opts, err := req.FormatterOptions()
	if err != nil {
		return "", true, err
	}
	var formatter C.GhosttyFormatter
	if status := C.ghostty_formatter_terminal_new(nil, &formatter, t.handle); status != C.GHOSTTY_SUCCESS {
		return "", true, fmt.Errorf("ghostty formatter: status %d", status)
	}
	defer C.ghostty_formatter_free(formatter)
	emit := C.GhosttyFormatterFormat(C.GHOSTTY_FORMATTER_FORMAT_VT)
	if opts.Kind == "html" {
		emit = C.GHOSTTY_FORMATTER_FORMAT_HTML
	}
	trim, unwrap, extras := C.bool(opts.Trim), C.bool(opts.Unwrap), C.GhosttyFormatterExtras(opts.Extras)
	for _, option := range []struct {
		key   C.GhosttyFormatterOption
		value unsafe.Pointer
	}{
		{C.GHOSTTY_FORMATTER_OPT_EMIT, unsafe.Pointer(&emit)},
		{C.GHOSTTY_FORMATTER_OPT_UNWRAP, unsafe.Pointer(&unwrap)},
		{C.GHOSTTY_FORMATTER_OPT_TRIM, unsafe.Pointer(&trim)},
		{C.GHOSTTY_FORMATTER_OPT_EXTRAS, unsafe.Pointer(&extras)},
	} {
		if status := C.ghostty_formatter_set(formatter, option.key, option.value); status != C.GHOSTTY_SUCCESS {
			return "", true, fmt.Errorf("ghostty formatter option %d: status %d", option.key, status)
		}
	}
	text, err := formatText(formatter)
	return text, true, err
}

func formatText(formatter C.GhosttyFormatter) (string, error) {
	var n C.size_t
	status := C.ghostty_formatter_format_buf(formatter, nil, 0, &n)
	if status == C.GHOSTTY_SUCCESS && n == 0 {
		return "", nil
	}
	if status != C.GHOSTTY_OUT_OF_SPACE || n == 0 {
		return "", fmt.Errorf("ghostty format size: status %d", status)
	}
	if n > 8<<20 {
		return "", fmt.Errorf("too_large: terminal content exceeds capture limit")
	}
	buf := make([]byte, int(n))
	status = C.ghostty_formatter_format_buf(formatter, (*C.uint8_t)(unsafe.Pointer(&buf[0])), n, &n)
	if status != C.GHOSTTY_SUCCESS {
		return "", fmt.Errorf("ghostty format: status %d", status)
	}
	return string(buf[:int(n)]), nil
}

func (t Emulator) Resize(columns, rows, width, height int) error {
	if status := C.ghostty_terminal_resize(t.handle, C.uint16_t(columns), C.uint16_t(rows), C.uint32_t(width), C.uint32_t(height)); status != 0 {
		return fmt.Errorf("ghostty resize: status %d", status)
	}
	return nil
}

func (t Emulator) Snapshot() ([]byte, error) {
	var n C.size_t
	status := C.ghostty_snapshot_encode_buf(t.handle, nil, 0, &n)
	if status != C.GHOSTTY_OUT_OF_SPACE || n == 0 || n > 8<<20 {
		return nil, fmt.Errorf("ghostty snapshot size: %d bytes, status %d", n, status)
	}
	buf := make([]byte, int(n))
	status = C.ghostty_snapshot_encode_buf(t.handle, (*C.uint8_t)(unsafe.Pointer(&buf[0])), n, &n)
	if status != 0 {
		return nil, fmt.Errorf("ghostty snapshot: status %d", status)
	}
	return buf[:int(n)], nil
}

const SnapshotsAvailable = true

func (t Emulator) Mode(number uint16) bool {
	if t.handle == nil {
		return false
	}
	config := C.GhosttyTerminalModeConfig{mode: C.ghostty_mode_new(C.uint16_t(number), false)}
	return C.ghostty_terminal_get(t.handle, C.GHOSTTY_TERMINAL_DATA_MODE, unsafe.Pointer(&config)) == 0 && bool(config.value)
}

func (t Emulator) Modes() any {
	screen := Screen("primary")
	if t.handle != nil && t.activeScreen() == C.GHOSTTY_TERMINAL_SCREEN_ALTERNATE {
		screen = "alternate"
	}
	modes := make([]ModeStatus, 0, len(terminalModes))
	for _, m := range terminalModes {
		config := C.GhosttyTerminalModeConfig{mode: C.ghostty_mode_new(C.uint16_t(m.number), C.bool(m.ansi))}
		if C.ghostty_terminal_get(t.handle, C.GHOSTTY_TERMINAL_DATA_MODE, unsafe.Pointer(&config)) == 0 {
			modes = append(modes, ModeStatus{Name: m.name, Number: m.number, ANSI: m.ansi, Set: bool(config.value), Default: m.defaultSet})
		}
	}
	return ModesReply(screen, modes)
}

var terminalModes = [...]struct {
	name             string
	number           uint16
	ansi, defaultSet bool
}{
	{"disable_keyboard", 2, true, false},
	{"insert", 4, true, false},
	{"send_receive_mode", 12, true, true},
	{"linefeed", 20, true, false},
	{"cursor_keys", 1, false, false},
	{"132_column", 3, false, false},
	{"slow_scroll", 4, false, false},
	{"reverse_colors", 5, false, false},
	{"origin", 6, false, false},
	{"wraparound", 7, false, true},
	{"autorepeat", 8, false, false},
	{"mouse_event_x10", 9, false, false},
	{"cursor_blinking", 12, false, false},
	{"cursor_visible", 25, false, true},
	{"enable_mode_3", 40, false, false},
	{"reverse_wrap", 45, false, false},
	{"alt_screen_legacy", 47, false, false},
	{"keypad_keys", 66, false, false},
	{"backarrow_key_mode", 67, false, false},
	{"enable_left_and_right_margin", 69, false, false},
	{"mouse_event_normal", 1000, false, false},
	{"mouse_event_button", 1002, false, false},
	{"mouse_event_any", 1003, false, false},
	{"focus_event", 1004, false, false},
	{"mouse_format_utf8", 1005, false, false},
	{"mouse_format_sgr", 1006, false, false},
	{"mouse_alternate_scroll", 1007, false, true},
	{"mouse_format_urxvt", 1015, false, false},
	{"mouse_format_sgr_pixels", 1016, false, false},
	{"ignore_keypad_with_numlock", 1035, false, true},
	{"alt_esc_prefix", 1036, false, true},
	{"alt_sends_escape", 1039, false, false},
	{"reverse_wrap_extended", 1045, false, false},
	{"alt_screen", 1047, false, false},
	{"save_cursor", 1048, false, false},
	{"alt_screen_save_cursor_clear_enter", 1049, false, false},
	{"bracketed_paste", 2004, false, false},
	{"synchronized_output", 2026, false, false},
	{"grapheme_cluster", 2027, false, true},
	{"report_color_scheme", 2031, false, false},
	{"report_visibility", 2033, false, false},
	{"in_band_size_reports", 2048, false, false},
	{"kitty_paste_events", 5522, false, false},
}
