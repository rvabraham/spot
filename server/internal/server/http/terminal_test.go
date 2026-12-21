package http

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/rvabraham/spot/server/blocks/terminal"
	"github.com/rvabraham/spot/server/internal/netapi"
	"github.com/rvabraham/spot/server/internal/session"
	"github.com/rvabraham/spot/server/sdk/apitypes"
)

func TestTerminalRestoresSnapshotBeforeStartingChild(t *testing.T) {
	if !terminal.SnapshotsAvailable {
		t.Skip("requires Ghostty")
	}
	emu, err := terminal.NewEmulator(79, 23)
	if err != nil {
		t.Fatal(err)
	}
	defer emu.Close()
	emu.Write([]byte("saved marker"))
	var snapshot bytes.Buffer
	if err := terminal.SaveScreen(&snapshot, emu.Snapshot, []byte("saved marker"), 9, 17); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	sess, err := session.New(TerminalCreator(), session.WithSnapshotDecoder(func(_ context.Context, data []byte) error {
		_, err := terminal.ReadSavedState(data)
		return err
	}))
	if err != nil {
		t.Fatal(err)
	}
	defer sess.Close()
	block, err := sess.RegisterBlock(ctx, session.BlockRecord{
		BlockID: apitypes.NewBlockID(), CreatorName: terminal.Name, Flavor: terminal.ShellFlavor,
		Options:  json.RawMessage(`{"shell":"none","command":["/bin/cat"],"initial_input":"should-not-replay\\n"}`),
		Snapshot: snapshot.Bytes(),
	})
	if err != nil {
		t.Fatal(err)
	}
	err = sess.WithBlockImplementation(block.ID(), func(impl session.BlockImplementation) error {
		b := impl.(*terminalBlock)
		b.mu.Lock()
		defer b.mu.Unlock()
		if b.wraps.columns != 79 || b.wraps.rows != 23 || b.cellWidth != 9 || b.cellHeight != 17 ||
			string(b.output) != "saved marker" {
			t.Fatalf("restored geometry or output differs: %+v %dx%d %q", b.wraps, b.cellWidth, b.cellHeight, b.output)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

func TestTerminalReportsAndBlob(t *testing.T) {
	var events []string
	b := &terminalBlock{}
	emit := func(kind string, _ any) { events = append(events, kind) }
	b.reports.consume([]byte("plain\x1b]0;ti"), emit)
	b.reports.consume([]byte("tle\x1b"), emit)
	b.reports.consume([]byte("\\\x1b]52;c;eHl6\x07\x1b]7501;id=a:state=done\x07\x1b]7501;state=clear:id=a\x07"), emit)
	if !slices.Equal(events, []string{"title_changed", "clipboard_written", "program_status_changed", "program_status_removed"}) {
		t.Fatal(events)
	}
	ctx := context.Background()
	out, err := b.CallAPI(ctx, "clipboard_read", nil)
	if err != nil || out.(map[string]any)["data"] != "xyz" || b.reports.title != "title" || len(b.reports.status) != 0 {
		t.Fatal(out, err)
	}
	b.output = []byte("abcédef")
	out, err = b.CallAPI(ctx, "format", json.RawMessage(`{"max_bytes":4}`))
	if err != nil {
		t.Fatal(err)
	}
	prefix := out.(map[string]any)
	args, err := json.Marshal(map[string]any{"id": prefix["id"], "offset": len(prefix["content"].(string))})
	if err != nil {
		t.Fatal(err)
	}
	out, err = b.CallAPI(ctx, "blob_read", args)
	if err != nil || prefix["content"] != "abc" || out.(map[string]any)["data"] != "édef" || out.(map[string]any)["eof"] != true {
		t.Fatal(prefix, out, err)
	}
}

func TestTerminalBellOutsideOSC(t *testing.T) {
	var events []string
	var reports terminalReports
	reports.consume([]byte("\a\x1b]0;title\a"), func(kind string, _ any) { events = append(events, kind) })
	if !slices.Equal(events, []string{"bell", "title_changed"}) {
		t.Fatal(events)
	}
}

func TestTerminalTitleAndBellEventRate(t *testing.T) {
	var reports terminalReports
	start := time.Now()
	seen := map[string][]time.Time{}
	for i := 0; i < 320; i++ {
		now := start.Add(time.Duration(i) * time.Second / 64)
		reports.consumeAt([]byte("\a\x1b]0;"+strconv.Itoa(i)+"\a"), func(kind string, _ any) {
			seen[kind] = append(seen[kind], now)
		}, now)
	}
	for _, kind := range []string{"bell", "title_changed"} {
		times := seen[kind]
		if len(times) != 46 {
			t.Fatalf("%s: got %d events", kind, len(times))
		}
		for i := 10; i < len(times); i++ {
			if times[i].Sub(times[i-10]) < time.Second {
				t.Fatalf("%s: more than 10 events in a rolling second", kind)
			}
		}
	}
	reports.consumeAt([]byte("\a\x1b]0;tail\a"), func(kind string, _ any) {
		seen[kind] = append(seen[kind], start.Add(6*time.Second))
	}, start.Add(6*time.Second))
	if len(seen["bell"]) != 47 || len(seen["title_changed"]) != 47 || reports.title != "tail" {
		t.Fatal("reports did not resume after idle")
	}
}

func TestTerminalLastInput(t *testing.T) {
	b := new(terminalBlock)
	ctx := context.Background()
	if err := b.BlockInput(ctx, "focus", json.RawMessage(`{"action":"out"}`)); err != nil || !b.inputActivity.LastInput().IsZero() {
		t.Fatal(b.inputActivity.LastInput(), err)
	}
	start := time.Now()
	if err := b.BlockInput(ctx, "key", json.RawMessage(`{"action":"release"}`)); err != nil || b.inputActivity.LastInput().Before(start) {
		t.Fatal(b.inputActivity.LastInput(), err)
	}
}

func TestTerminalTitleAndPwdKeepReportOwner(t *testing.T) {
	first := &terminal.ProcessRef{PID: 12, Name: "shell"}
	owner := first
	b := terminalBlock{reports: terminalReports{owner: func() *terminal.ProcessRef { return owner }}}
	var events []map[string]any
	b.reports.consume([]byte("\x1b]0;title\a\x1b]7;/cwd\a"), func(_ string, payload any) {
		events = append(events, payload.(map[string]any))
	})
	if len(events) != 2 {
		t.Fatalf("got %d events, want 2", len(events))
	}
	owner = &terminal.ProcessRef{PID: 14, Name: "other"}
	for i, method := range []string{"title", "pwd"} {
		reply, err := b.CallAPI(context.Background(), method, nil)
		if err != nil || reply.(map[string]any)["owner"] != first || events[i]["owner"] != first {
			t.Fatalf("%s reply = %v, event = %v, err = %v", method, reply, events[i], err)
		}
	}
	b.reports.consume([]byte("\x1bc"), func(string, any) {})
	if b.reports.pwd != "" || b.reports.pwdOwner != nil || b.reports.titleOwner != first {
		t.Fatal("reset did not clear the working-directory stamp")
	}
}

func TestTerminalProgressRequiresActiveReportToRemove(t *testing.T) {
	var events []string
	var reports terminalReports
	reports.consume([]byte("\x1b]9;4;0\a\x1b]9;4;1;20\a\x1b]9;4;0\a\x1b]9;4;0\a"), func(kind string, payload any) {
		if kind != "progress_report" {
			t.Fatalf("unexpected event %s", kind)
		}
		events = append(events, payload.(map[string]any)["state"].(string))
	})
	if !slices.Equal(events, []string{"set", "remove"}) {
		t.Fatal(events)
	}
}

func TestTerminalProgramStatusLifetime(t *testing.T) {
	var events []terminal.ProgramStatusRemoved
	var reply string
	r := terminalReports{reply: func(s string) { reply = s }}
	emit := func(kind string, value any) {
		if kind == "program_status_removed" {
			events = append(events, value.(terminal.ProgramStatusRemoved))
		}
	}
	r.consume([]byte("\x1b]7501;?\x1b\\\x1b]7501;state=idle:app=build\a"+
		"\x1b]7501;id=build/test:state=blocked:kind=question:progress=25:msg=VGVzdA\a"+
		"\x1b]7501;id=build/package:state=done\a\x1b]7501;state=error:id=bad//id\a"+
		"\x1b]7501;state=done:title=Cg==\a"), emit)
	records := r.status.Records().Records
	if len(records) != 3 || records[0].State != "idle" || records[1].ID != "build/package" ||
		records[2].EffectiveApp != "build" || records[2].Message != "Test" || records[2].Progress == nil ||
		*records[2].Progress != 25 || records[2].Kind != "question" || reply != terminal.ProgramStatusQueryReply {
		t.Fatalf("wrong status records or query reply: %+v, %q", records, reply)
	}
	r.consume([]byte("\x1b]133;A\a\x1b]7501;id=build:state=clear\a\x1bc"), emit)
	if len(r.status) != 0 || len(events) != 3 ||
		events[0].Reason != "prompt" || !slices.Equal(events[0].IDs, []string{"build/test"}) ||
		events[1].Reason != "clear" || !slices.Equal(events[1].IDs, []string{"build/package"}) ||
		events[2].Reason != "reset" || !slices.Equal(events[2].IDs, []string{""}) {
		t.Fatalf("wrong removals: %+v; remaining: %+v", events, r.status)
	}
}

func TestTerminalWorkingStatusInvalidatesForegroundObservation(t *testing.T) {
	var forgotten []int
	r := terminalReports{
		owner:            func() *terminal.ProcessRef { return &terminal.ProcessRef{PID: 123, Name: "sh"} },
		forgetForeground: func(pid int) { forgotten = append(forgotten, pid) },
	}
	r.consume([]byte("\x1b]7501;state=idle\a\x1b]7501;state=working\a\x1b]7501;state=blocked\a\x1b]7501;state=done\a"), func(string, any) {})
	if !slices.Equal(forgotten, []int{123, 123}) {
		t.Fatalf("invalidated foreground observations: %v", forgotten)
	}
}

func TestTerminalDelayedStatusWhileNextCommandRuns(t *testing.T) {
	if _, err := os.Stat("/bin/zsh"); err != nil {
		t.Skip("/bin/zsh unavailable")
	}
	sess, err := session.New(TerminalCreator())
	if err != nil {
		t.Fatal(err)
	}
	defer sess.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	block, err := sess.NewBlock(ctx, "com.superlogical.terminal.shell", session.WithBlockOptions(json.RawMessage(`{"command":["/bin/zsh","-f"],"shell":"none"}`)))
	if err != nil {
		t.Fatal(err)
	}
	events := make(chan apitypes.SessionEventPayload, 64)
	stop := sess.EventListener(events)
	defer stop()
	data, err := json.Marshal(map[string]string{
		"data": "sleep 3; printf '\\033]7501;id=parity:state=working:progress=41:msg=UzIzIFdvcmtpbmc=\\007'; sleep 40\r",
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := sess.CallBlockAPI(ctx, block.ID(), "com.superlogical.terminal", "write", data); err != nil {
		t.Fatal(err)
	}
	var check <-chan time.Time
	for {
		select {
		case event := <-events:
			if e, ok := event.(apitypes.BlockEvent); ok {
				if e.Kind == "program_status_changed" {
					check = time.After(500 * time.Millisecond)
				}
			}
		case <-check:
			status, err := sess.CallBlockAPI(ctx, block.ID(), "com.superlogical.terminal", "program_status", nil)
			if err != nil {
				t.Fatal(err)
			}
			if records := status.(terminal.ProgramStatusResp).Records; len(records) != 1 || records[0].ID != "parity" {
				t.Fatalf("expected the status to remain while sleep runs, got %+v", records)
			}
			return
		case <-ctx.Done():
			t.Fatal("no working status event")
		}
	}
}

func TestTerminalStyledFormat(t *testing.T) {
	if !terminal.SnapshotsAvailable {
		t.Skip("requires Ghostty")
	}
	emulator, err := terminal.NewEmulator(80, 24)
	if err != nil {
		t.Fatal(err)
	}
	defer emulator.Close()
	emulator.Write([]byte("\x1b]4;1;rgb:24/68/ac\x1b\\\x1b[31mstyled"))
	for _, tc := range []struct {
		args  string
		parts []string
	}{
		{`{"format":"html","trim":true}`, []string{"styled", "color: var(--vt-palette-1)"}},
		{`{"format":"vt","trim":true,"extra_palette":true}`, []string{"styled", "\x1b]4;1;"}},
	} {
		block := terminalBlock{emulator: emulator}
		value, err := block.CallAPI(context.Background(), "format", json.RawMessage(tc.args))
		if err != nil {
			t.Fatal(err)
		}
		for _, part := range tc.parts {
			if !strings.Contains(value.(map[string]any)["content"].(string), part) {
				t.Fatalf("capture %s missing %q: %v", tc.args, part, value)
			}
		}
	}
}

func TestTerminalForegroundStatus(t *testing.T) {
	var changes []terminal.ProcessChanged
	b := terminalBlock{emit: func(kind string, payload any) {
		if kind == "process_changed" {
			changes = append(changes, payload.(terminal.ProcessChanged))
		}
	}}
	b.reports.owner = b.foreground.Current
	working := &terminal.ProcessInfo{PID: 20, Name: "build"}
	b.updateForeground(working, nil)
	b.reports.consume([]byte("\x1b]7501;id=compile:state=working\a\x1b]7501;id=report:state=done\a"), b.emit)
	if got := b.reports.status["compile"].Owner; got == nil || *got != *working.Ref() {
		t.Fatalf("report owner = %+v", got)
	}
	b.updateForeground(working, nil)
	b.updateForeground(&terminal.ProcessInfo{PID: 20, Name: "shell"}, nil)
	if len(changes) != 2 || changes[0].Generation != 1 || changes[1].Generation != 2 ||
		len(b.reports.status) != 1 || b.reports.status["report"].State != "done" {
		t.Fatal(changes, b.reports.status)
	}
}

func TestTerminalCaptureEncodedBudget(t *testing.T) {
	b := &terminalBlock{output: []byte("A<&éZ")}
	ctx := context.Background()
	out, err := b.CallAPI(ctx, "format", json.RawMessage(`{"max_bytes":7}`))
	if err != nil || out.(map[string]any)["content"] != "A<" || out.(map[string]any)["total"] != 6 {
		t.Fatal(out, err)
	}
	out, err = b.CallAPI(ctx, "blob_read", json.RawMessage(`{"offset":2,"max_bytes":1}`))
	if err != nil || out.(map[string]any)["data"] != "&" || out.(map[string]any)["eof"] != false {
		t.Fatal(out, err)
	}
	out, err = b.CallAPI(ctx, "blob_read", json.RawMessage(`{"offset":4,"max_bytes":1}`))
	if err != nil || out.(map[string]any)["data"] != "\uFFFD" || out.(map[string]any)["eof"] != false {
		t.Fatal(out, err)
	}
	out, err = b.CallAPI(ctx, "blob_read", json.RawMessage(`{"offset":100}`))
	if err != nil || out.(map[string]any)["data"] != "" || out.(map[string]any)["eof"] != true {
		t.Fatal(out, err)
	}
}

func TestTerminalRejectsInvalidCaptureArguments(t *testing.T) {
	b := &terminalBlock{}
	for _, tc := range []struct{ method, input string }{
		{"format", `{"format":"unknown"}`},
		{"format", `{"max_bytes":-1}`},
		{"blob_read", `{"offset":-1}`},
		{"clipboard_read", `{"max_bytes":-1}`},
	} {
		if _, err := b.CallAPI(context.Background(), tc.method, json.RawMessage(tc.input)); !errors.Is(err, &netapi.InvalidRequestError{}) {
			t.Errorf("%s %s: got %v, want bad_request", tc.method, tc.input, err)
		}
	}
}

func TestTerminalInitialSizeAndResizeMetrics(t *testing.T) {
	ctx := context.Background()
	sess, err := session.New(TerminalCreator())
	if err != nil {
		t.Fatal(err)
	}
	defer sess.Close()
	b, err := sess.NewBlock(ctx, "com.superlogical.terminal.shell", session.WithBlockOptions(json.RawMessage(`{"shell":"none","command":["/bin/cat"],"size":{"columns":65,"rows":18,"cell_width_px":10,"cell_height_px":20}}`)))
	if err != nil {
		t.Fatal(err)
	}
	call := func(method, args string) (any, error) {
		return sess.CallBlockAPI(ctx, b.ID(), "com.superlogical.terminal", method, json.RawMessage(args))
	}
	for _, args := range []string{
		`{"columns":65,"rows":18,"cell_width_px":10}`,
		`{"columns":65,"rows":18,"cell_width_px":0,"cell_height_px":20}`,
		`{"columns":65536,"rows":18}`,
	} {
		if _, err := call("resize", args); !errors.Is(err, &netapi.InvalidRequestError{}) {
			t.Errorf("resize %s: got %v, want bad_request", args, err)
		}
	}
	v, err := call("size", "{}")
	size, _ := v.(map[string]any)
	if err != nil || size["columns"] != 65 || size["rows"] != 18 || size["cell_width_px"] != 10 || size["cell_height_px"] != 20 {
		t.Fatal(v, err)
	}
}

func TestTerminalCaptureResultIDs(t *testing.T) {
	ctx := context.Background()
	b := &terminalBlock{output: []byte("first")}
	first, err := b.CallAPI(ctx, "format", json.RawMessage(`{"max_bytes":1}`))
	if err != nil || first.(map[string]any)["id"] != uint64(1) {
		t.Fatal(first, err)
	}
	b.output = []byte("second")
	second, err := b.CallAPI(ctx, "format", json.RawMessage(`{"max_bytes":1}`))
	if err != nil || second.(map[string]any)["id"] != uint64(2) {
		t.Fatal(second, err)
	}
	for _, test := range []struct{ args, want string }{{`{"id":1,"offset":1}`, "irst"}, {`{}`, "second"}} {
		got, err := b.CallAPI(ctx, "blob_read", json.RawMessage(test.args))
		if err != nil || got.(map[string]any)["data"] != test.want {
			t.Fatal(got, err)
		}
	}
	_, err = b.CallAPI(ctx, "blob_read", json.RawMessage(`{"id":3,"offset":7}`))
	if err == nil || !strings.HasPrefix(err.Error(), "not_found:") ||
		!strings.Contains(err.Error(), "reading result 3 at byte 7") {
		t.Fatal(err)
	}
}

func TestTerminalEnvironmentOptions(t *testing.T) {
	t.Setenv("SPOT_TEST_TERMINAL_DROP", "inherited")
	sess, err := session.New(TerminalCreator())
	if err != nil {
		t.Fatal(err)
	}
	defer sess.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	destination := filepath.Join(t.TempDir(), "env")
	options, err := json.Marshal(map[string]any{
		"shell":   "none",
		"command": []string{"/bin/sh", "-c", `printf '%s:%s' "${SPOT_TEST_TERMINAL_DROP-unset}" "$SPOT_TEST_TERMINAL_VALUE" > "$1"`, "sh", destination},
		"env":     map[string]any{"SPOT_TEST_TERMINAL_DROP": false, "SPOT_TEST_TERMINAL_VALUE": 52.5},
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := sess.NewBlock(ctx, "com.superlogical.terminal.shell", session.WithBlockOptions(json.RawMessage(options))); err != nil {
		t.Fatal(err)
	}
	for ctx.Err() == nil {
		if data, err := os.ReadFile(destination); err == nil && len(data) > 0 {
			if string(data) != "unset:52.5" {
				t.Fatalf("unexpected child environment: %q", data)
			}
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("terminal did not write environment output")
}

func TestTerminalPTYInputAndCapture(t *testing.T) {
	sess, err := session.New(TerminalCreator())
	if err != nil {
		t.Fatal(err)
	}
	defer sess.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	block, err := sess.NewBlock(ctx, "com.superlogical.terminal.shell", session.WithBlockOptions(json.RawMessage(`{"command":["/bin/cat"],"shell":"none"}`)))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := sess.CallBlockAPI(ctx, block.ID(), "com.superlogical.terminal", "resize", json.RawMessage(`{"columns":6,"rows":10}`)); err != nil {
		t.Fatal(err)
	}
	if err := sess.SendBlockInput(ctx, block.ID(), "paste", json.RawMessage(`{"text":"pty-marker"}`)); err != nil {
		t.Fatal(err)
	}
	if err := sess.SendBlockInput(ctx, block.ID(), "key", json.RawMessage(`{"key":"enter","action":"press"}`)); err != nil {
		t.Fatal(err)
	}
	tick := time.NewTicker(10 * time.Millisecond)
	defer tick.Stop()
	for {
		value, err := sess.CallBlockAPI(ctx, block.ID(), "com.superlogical.terminal", "format", json.RawMessage(`{"format":"text","unwrap":true}`))
		if err != nil {
			t.Fatal(err)
		}
		if strings.Count(value.(map[string]any)["content"].(string), "pty-marker\n") == 2 {
			wrapped, err := sess.CallBlockAPI(ctx, block.ID(), "com.superlogical.terminal", "format", json.RawMessage(`{"format":"text"}`))
			if err != nil || wrapped.(map[string]any)["content"] != "pty-ma\nrker\npty-ma\nrker\n" {
				t.Fatalf("wrong soft wraps: %v, %v", wrapped, err)
			}
			return
		}
		select {
		case <-tick.C:
		case <-ctx.Done():
			t.Fatalf("expected PTY echo and child output, got %v", value)
		}
	}
}

func TestTerminalResizeOwnership(t *testing.T) {
	ctx := context.Background()
	sess, err := session.New(TerminalCreator())
	if err != nil {
		t.Fatal(err)
	}
	defer sess.Close()
	block, err := sess.NewBlock(ctx, "com.superlogical.terminal.shell", session.WithBlockOptions(json.RawMessage(`{"command":["/bin/cat"],"shell":"none"}`)))
	if err != nil {
		t.Fatal(err)
	}
	err = sess.WithBlockImplementation(block.ID(), func(impl session.BlockImplementation) error {
		b := impl.(*terminalBlock)
		call := func(client, method, args string) map[string]any {
			out, err := b.CallAPI(context.WithValue(ctx, connectionKey{}, &connectionScope{id: client}), method, json.RawMessage(args))
			if err != nil {
				t.Fatal(err)
			}
			result, _ := out.(map[string]any)
			return result
		}
		call("a", "resize", `{"columns":52,"rows":14}`)
		b.SessionEvent(ctx, apitypes.BlockOwnerChanged{Owner: "a"})
		call("b", "resize", `{"columns":40,"rows":10,"cell_width_px":9,"cell_height_px":15}`)
		size := call("a", "size", "{}")
		desired := size["desired"].([]terminalDesired)
		if size["columns"] != 52 || size["cell_width_px"] != 8 || *size["owner"].(*string) != "a" ||
			len(desired) != 2 || desired[0].Client != "b" || desired[0].Columns != 40 || desired[0].Updated.IsZero() {
			t.Fatalf("owned grid or desired grid: %v", size)
		}
		b.SessionEvent(ctx, apitypes.BlockOwnerChanged{Owner: "b"})
		size = call("b", "size", "{}")
		if size["columns"] != 40 || size["rows"] != 10 || *size["owner"].(*string) != "b" {
			t.Fatalf("takeover did not apply desired grid: %v", size)
		}
		if size["cell_width_px"] != 9 || size["cell_height_px"] != 15 {
			t.Fatalf("takeover did not apply desired cell size: %v", size)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

func TestTerminalWrapsAcrossOutputChunks(t *testing.T) {
	wraps := terminalWraps{columns: 3}
	out := wraps.appendOutput(nil, []byte("ab\xe7"))
	out = wraps.appendOutput(out, []byte("\x95\x8cZ\r\nend\r\n"))
	if wrapped := string(wraps.capture(out, false)); wrapped != "ab\n界Z\nend\n" {
		t.Fatalf("wrapped output: %q", wrapped)
	}
	if unwrapped := string(wraps.capture(out, true)); unwrapped != "ab界Z\nend\n" {
		t.Fatalf("unwrapped output: %q", unwrapped)
	}
}

func TestTerminalCaptureASCIIControlWidths(t *testing.T) {
	wraps := terminalWraps{columns: 3}
	out := wraps.appendOutput(nil, []byte("abc\x7f\x01d\bEF\r\nA\tB"))
	if got := string(wraps.capture(out, false)); got != "abc\x7f\x01\nd\bEF\nA\t\nB" {
		t.Fatalf("wrapped output: %q", got)
	}
}

func TestTerminalWrapsLimitsOversizedOutput(t *testing.T) {
	wraps := terminalWraps{columns: 80}
	out := wraps.appendOutput(nil, []byte("previous"))
	out = wraps.appendOutput(out, bytes.Repeat([]byte("x"), terminalCaptureLimit+1))
	if len(out) != terminalCaptureLimit || out[0] != 'x' || out[len(out)-1] != 'x' {
		t.Fatalf("unexpected retained output length %d", len(out))
	}
}

func TestTerminalThemeOwnership(t *testing.T) {
	b := &terminalBlock{owner: "a"}
	withClient := func(id string) context.Context {
		return context.WithValue(context.Background(), connectionKey{}, &connectionScope{id: id})
	}
	if _, err := b.setTheme(withClient("b"), terminal.Theme{Palette: []string{"1=#2468ac"}}); err != nil || len(b.theme) != 0 {
		t.Fatal(string(b.theme), err)
	}
	if _, err := b.setTheme(withClient("b"), terminal.Theme{Palette: []string{"256=2468ac"}}); err == nil {
		t.Fatal("accepted invalid palette index")
	}
	if len(b.themes) != 1 || !strings.Contains(string(b.themes[0].vt), "rgb:24/68/ac") {
		t.Fatalf("queued palette: %+v", b.themes)
	}
}

func TestTerminalInitialTheme(t *testing.T) {
	sess, err := session.New(TerminalCreator())
	if err != nil {
		t.Fatal(err)
	}
	defer sess.Close()
	options := json.RawMessage(`{"shell":"none","command":["/bin/cat"],"theme":{"background":"#102030"}}`)
	block, err := sess.NewBlock(context.Background(), terminal.ShellFlavor, session.WithBlockOptions(options))
	if err != nil {
		t.Fatal(err)
	}
	err = sess.WithBlockImplementation(block.ID(), func(impl session.BlockImplementation) error {
		b := impl.(*terminalBlock)
		b.mu.Lock()
		defer b.mu.Unlock()
		if !strings.Contains(string(b.theme), "rgb:10/20/30") {
			t.Fatalf("initial theme: %q", b.theme)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}
