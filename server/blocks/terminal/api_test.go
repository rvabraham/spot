package terminal

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestShellCommandAndPaste(t *testing.T) {
	login := true
	options := ShellOptions{Command: []string{"printf", "%s", "one two"}, Login: &login}
	argv, err := options.CommandLine("/bin/bash")
	if err != nil || !slices.Equal(argv, []string{"/bin/bash", "-l", "-c", `exec "$@"`, "/bin/bash", "printf", "%s", "one two"}) {
		t.Fatal(argv, err)
	}
	if got := PasteText("a\r\nb\x1b\x7fc", false); got != "a\rb  c" {
		t.Fatalf("unbracketed paste = %q", got)
	}
	if got := PasteText("a\nb\x1b", true); got != "\x1b[200~a\nb \x1b[201~" {
		t.Fatalf("bracketed paste = %q", got)
	}
}

func TestForegroundProcessSamples(t *testing.T) {
	var sampler ProcessSampler
	var loads int
	now := time.Now()
	clock := func() time.Time { return now }
	load := func(context.Context) (map[int]ProcessEntry, error) {
		loads++
		return map[int]ProcessEntry{loads: {}}, nil
	}
	check := func(want int) {
		t.Helper()
		table, err := sampler.sampleWith(context.Background(), clock, load)
		if _, ok := table[want]; err != nil || !ok || loads != want {
			t.Fatalf("sample %d: table=%v loads=%d err=%v", want, table, loads, err)
		}
	}
	check(1)
	now = now.Add(foregroundSampleTTL - time.Nanosecond)
	check(1)
	now = now.Add(time.Nanosecond)
	check(2)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := sampler.sampleWith(ctx, clock, load); err != context.Canceled || loads != 2 {
		t.Fatalf("canceled sample: loads=%d err=%v", loads, err)
	}
}

func TestEncodeInputBatch(t *testing.T) {
	text, paste, key := "prefix:", "a\nb\x1b", "enter"
	parts := []InputPart{{Text: &text}, {Paste: &paste}, {Key: &key}}
	encodeKey := func(input KeyInput) (string, error) { return input.Bytes(), nil }
	for _, test := range []struct {
		bracketed bool
		want      string
	}{{false, "prefix:a\rb \r"}, {true, "prefix:\x1b[200~a\nb \x1b[201~\r"}} {
		if data, err := EncodeInput(parts, test.bracketed, encodeKey); err != nil || data != test.want {
			t.Fatalf("batch: %q, %v", data, err)
		}
	}
	unknown := "invalid-key"
	for _, part := range []InputPart{{}, {Text: &text, Paste: &paste}, {Key: &unknown}} {
		if data, err := EncodeInput([]InputPart{{Text: &text}, part}, false, encodeKey); err == nil || data != "" {
			t.Fatalf("invalid batch: %q, %v", data, err)
		}
	}
}

func TestInputWrites(t *testing.T) {
	var output strings.Builder
	var steps []string
	schedule := func() { steps = append(steps, "schedule") }
	prepare := func() error { steps = append(steps, "key"); return nil }
	if handled, err := (KeyInput{Key: "key_c", Mods: "ctrl", Action: "release"}).Write(&output, prepare, schedule); !handled || err != nil || len(steps) != 0 {
		t.Fatal(handled, err, steps)
	}
	if handled, err := (KeyInput{Key: "key_c", Mods: "ctrl"}).Write(&output, prepare, schedule); !handled || err != nil {
		t.Fatal(handled, err)
	}
	if err := WritePaste(&output, "a\nb", func() (bool, error) {
		steps = append(steps, "paste")
		return true, nil
	}, schedule); err != nil {
		t.Fatal(err)
	}
	if err := WriteFocus(&output, "out", func(focused bool) (bool, bool) {
		if focused {
			t.Fatal("unexpected focus-in")
		}
		steps = append(steps, "focus")
		return true, true
	}, schedule); err != nil {
		t.Fatal(err)
	}
	if output.String() != "\x03\x1b[200~a\nb\x1b[201~\x1b[O" || !slices.Equal(steps, []string{"key", "schedule", "paste", "schedule", "focus", "schedule"}) {
		t.Fatal(output.String(), steps)
	}
	if err := WriteMouse(&output, nil, schedule); err != nil || len(steps) != 6 {
		t.Fatal(err, steps)
	}
	output.Reset()
	if err := WriteMouse(&output, []byte("\x1b[<0;1;1M"), schedule); err != nil || output.String() != "\x1b[<0;1;1M" || len(steps) != 7 {
		t.Fatal(err, output.String(), steps)
	}
}

func TestDispatchInputRejectsInvalidPointerEvent(t *testing.T) {
	called := false
	mouse := func(MouseEvent) error { called = true; return nil }
	for _, payload := range []string{`{`, `{"action":"not-an-action"}`} {
		if err := DispatchInput("mouse", json.RawMessage(payload), nil, nil, nil, mouse, nil); err == nil || called {
			t.Fatalf("invalid mouse event %q: called=%t, error=%v", payload, called, err)
		}
	}
}

func TestLifetimeCloseOnce(t *testing.T) {
	var lifetime Lifetime
	var ports PortWatch
	done := make(chan struct{})
	var steps []string
	for range 2 {
		err := lifetime.Close(
			func() { steps = append(steps, "stop") }, nil,
			func() { steps = append(steps, "uploads") },
			func() { steps = append(steps, "child"); close(done) },
			done, &ports, func() { steps = append(steps, "screen") },
		)
		if err != nil {
			t.Fatal(err)
		}
	}
	if !ports.ended || !slices.Equal(steps, []string{"stop", "uploads", "child", "screen"}) {
		t.Fatal(steps, ports.ended)
	}
}

func TestSaveScreen(t *testing.T) {
	var out bytes.Buffer
	if err := SaveScreen(&out, func() ([]byte, error) { return []byte("screen"), nil }, []byte("output"), 8, 16); err != nil {
		t.Fatal(err)
	}
	state, err := ReadSavedState(out.Bytes())
	if err != nil || string(state.Screen) != "screen" || string(state.Output) != "output" || state.CellWidth != 8 || state.CellHeight != 16 {
		t.Fatal(state, err)
	}
}

func TestForegroundDue(t *testing.T) {
	now := time.Now()
	if delay := foregroundDue(now.Add(-20*time.Millisecond), now.Add(-10*time.Millisecond), now); delay != 90*time.Millisecond {
		t.Fatalf("quiet period delay: %v", delay)
	}
	if delay := foregroundDue(now.Add(-990*time.Millisecond), now, now); delay != 10*time.Millisecond {
		t.Fatalf("maximum delay: %v", delay)
	}
}

func TestTerminalChildEnvironment(t *testing.T) {
	home := t.TempDir()
	if initial := DecideTerm(home, "auto"); initial.Name != "xterm-256color" {
		t.Fatal(initial)
	}
	dir := filepath.Join(home, ".terminfo", "78")
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "xterm-rex"), []byte("entry"), 0600); err != nil {
		t.Fatal(err)
	}
	if installed := DecideTerm(home, "auto"); installed.Name != "xterm-rex" {
		t.Fatal(installed)
	}
	decision := DecideTerm(home, "custom-term")
	got := FillSystemEnv([]string{"TERM=first", "TERM=last", "TERM_PROGRAM=tmux", "TERM_PROGRAM_VERSION=1"}, decision.Name)
	if !slices.Equal(got, []string{"TERM=custom-term", "TERM_PROGRAM=spot"}) {
		t.Fatal(got)
	}
}

func TestExposeRexExecutable(t *testing.T) {
	dir := t.TempDir()
	creator := Creator{RexExecutable: filepath.Join(dir, "spot")}
	path := "PATH=/bin"
	got := creator.exposeRexExecutable([]string{path, "SPOT_BIN_DIR=/old"})
	want := []string{"SPOT_BIN_DIR=" + dir, "PATH=" + dir + string(os.PathListSeparator) + "/bin"}
	if !slices.Equal(got, want) || !slices.Equal(creator.exposeRexExecutable(got), []string{want[1], want[0]}) {
		t.Fatal(got)
	}
}

func TestTermCacheRefresh(t *testing.T) {
	home := t.TempDir()
	var cache TermCache
	if got := cache.Decide(home, "auto"); got.Name != "xterm-256color" {
		t.Fatal(got)
	}
	dir := filepath.Join(home, ".terminfo", "x")
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "xterm-rex"), []byte("entry"), 0600); err != nil {
		t.Fatal(err)
	}
	if got := cache.Decide(home, "auto"); got.Name != "xterm-256color" {
		t.Fatal(got)
	}
	cache.mu.Lock()
	cache.expires = time.Now().Add(-time.Second)
	cache.mu.Unlock()
	if got := cache.Decide(home, "auto"); got.Name != "xterm-256color" {
		t.Fatal(got)
	}
	deadline := time.Now().Add(time.Second)
	for cache.Decide(home, "auto").Name != "xterm-rex" {
		if time.Now().After(deadline) {
			t.Fatal("cache did not refresh")
		}
		time.Sleep(time.Millisecond)
	}
	if got := cache.Decide(home, "custom-term"); got.Name != "custom-term" {
		t.Fatal(got)
	}
}

func TestEndedPortWatch(t *testing.T) {
	var watch PortWatch
	done := make(chan struct{})
	close(done)
	watch.watch(done, nil, func() { t.Fatal("unexpected scan") })
	result := watch.Reply(context.Background(), done, 1)
	if !result.Complete() || len(result.Ports) != 0 {
		t.Fatal(result)
	}
}

func TestPortScanCompleteness(t *testing.T) {
	isLogin := func() bool { return childIsLogin(ProcessEntry{ProcessInfo: ProcessInfo{Path: "/usr/bin/login"}}) }
	if !scanComplete(nil, 10, nil) || !scanComplete([]int{10}, 10, isLogin) ||
		scanComplete([]int{11}, 10, isLogin) || scanComplete([]int{10, 11}, 10, isLogin) ||
		scanComplete([]int{10}, 10, func() bool { return false }) {
		t.Fatal("unexpected port scan completeness")
	}
}

func TestWatchProcessExit(t *testing.T) {
	cmd := exec.Command("sh", "-c", "read line")
	in, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer in.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	exited := make(chan struct{})
	WatchProcessExit(ctx, cmd.Process.Pid, func() { close(exited) })
	if err := in.Close(); err != nil {
		t.Error(err)
	}
	_ = cmd.Wait()
	select {
	case <-exited:
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
}

func TestPortWatchCancelsBackgroundScan(t *testing.T) {
	var watch PortWatch
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
	defer cancel()
	started, stopped := make(chan struct{}), make(chan struct{})
	var startedAt time.Time
	watch.Start(ctx, func(ctx context.Context) {
		startedAt = time.Now()
		close(started)
		<-ctx.Done()
		close(stopped)
	})
	hintAt := time.Now()
	watch.RequestChange(func(string, any) {})
	select {
	case <-started:
	case <-ctx.Done():
		t.Fatal("port watch did not start")
	}
	if startedAt.Sub(hintAt) >= time.Second {
		t.Fatal("port watch did not scan before the periodic tick")
	}
	watch.End()
	select {
	case <-stopped:
	case <-ctx.Done():
		t.Fatal("port watch did not cancel its scan")
	}
}

func TestDescribeAncestors(t *testing.T) {
	table := parseProcessTable("10 1 10 501 me login\n11 10 11 501 me shell\n12 11 12 501 me cat\n")
	pid, ancestors := ForegroundCommand(table, 12, 10)
	if pid != 12 || len(ancestors) != 2 || ancestors[0].PID != 11 || ancestors[1].PID != 10 {
		t.Fatal(pid, ancestors)
	}
	if pid, ancestors := ForegroundCommand(table, 12, 13); pid != 0 || ancestors != nil {
		t.Fatal(pid, ancestors)
	}
	entry := table[12]
	entry.Group = 9
	table[12] = entry
	if pid, ancestors := ForegroundCommand(table, 9, 10); pid != 12 || len(ancestors) != 2 {
		t.Fatal(pid, ancestors)
	}
}

func TestForegroundTracksDirectoryChanges(t *testing.T) {
	var tracker ForegroundTracker
	report := ProcessInfo{PID: 13, Name: "sh", Cwd: "/"}
	if change, ok := tracker.Update(&report, nil); !ok || change.Generation != 1 {
		t.Fatal(change, ok)
	}
	changed := report
	changed.Cwd = "/tmp"
	if change, ok := tracker.Update(&changed, nil); !ok || change.Generation != 2 || change.Foreground.Cwd != "/tmp" {
		t.Fatal(change, ok)
	}
	if change, ok := tracker.Update(&changed, nil); ok {
		t.Fatal(change)
	}
	changed.inExec = true
	if change, ok := tracker.Update(&changed, nil); !ok || change.Generation != 3 {
		t.Fatal(change, ok)
	}
}

func TestForegroundPublishesReusedPID(t *testing.T) {
	var tracker ForegroundTracker
	process := ProcessInfo{PID: 13, Name: "sh", Cwd: "/", start: "old"}
	tracker.Update(&process, nil)
	process.start = "new"
	if change, ok := tracker.Update(&process, nil); !ok || change.Generation != 2 {
		t.Fatal(change, ok)
	}
}

func TestForegroundPublishSkipsDuplicate(t *testing.T) {
	var tracker ForegroundTracker
	var events []string
	emit := func(kind string, _ any) { events = append(events, kind) }
	first := ProcessInfo{PID: 13, Name: "sh", Cwd: "/"}
	second := first
	second.Cwd = "/tmp"
	for _, process := range []*ProcessInfo{&first, &first, &second, nil, nil} {
		tracker.Publish(process, nil, nil, emit)
	}
	if !slices.Equal(events, []string{"process_changed", "process_changed", "process_changed"}) {
		t.Fatal(events)
	}
}

func TestForegroundPublishDetectsExecTransition(t *testing.T) {
	inExec := true
	tracker := ForegroundTracker{readInExec: func(pid int) bool {
		if pid != 13 {
			t.Fatalf("unexpected pid %d", pid)
		}
		return inExec
	}}
	info := ProcessInfo{PID: 13, Name: "sh"}
	var states []bool
	emit := func(_ string, payload any) {
		states = append(states, payload.(ProcessChanged).Foreground.inExec)
	}
	tracker.Publish(&info, nil, nil, emit)
	tracker.Publish(&info, nil, nil, emit)
	inExec = false
	tracker.Publish(&info, nil, nil, emit)
	if !slices.Equal(states, []bool{true, false}) || info.inExec {
		t.Fatal(states, info)
	}
}

func TestForegroundForgetPreservesOwnerUntilNextObservation(t *testing.T) {
	var tracker ForegroundTracker
	info := &ProcessInfo{PID: 14, Name: "sh"}
	tracker.Update(info, nil)
	tracker.Forget(info.PID)
	if tracker.seen.pid != info.PID {
		t.Fatal("forgot the matching foreground")
	}
	tracker.Forget(13)
	if tracker.seen != (foregroundIdentity{}) {
		t.Fatal("kept the stale foreground observation")
	}
	if owner := tracker.Current(); owner == nil || *owner != *info.Ref() {
		t.Fatalf("last published owner = %v", owner)
	}
	if _, changed := tracker.Update(info, nil); changed || tracker.seen.pid != info.PID {
		t.Fatal("next observation did not restore the cache without a duplicate event")
	}
}

func TestTransferBeginValidation(t *testing.T) {
	ctx := context.Background()
	const ref = "27fe77f7-de20-4b31-a1f1-1adb62e70240"
	if _, err := UploadBeginAPI(ctx, []byte(`{"ref":"upload:`+ref+`","name":"/a/b.txt","size":3}`), func(_ context.Context, req UploadRequest, name string) (any, error) {
		if name != "b.txt" || req.Count != 1 || req.Batch != req.Ref {
			t.Fatalf("invalid upload normalization %q, %+v", name, req)
		}
		return nil, nil
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := DownloadBeginAPI(ctx, []byte(`{"ref":"download:`+ref+`","path":""}`), func(context.Context, DownloadRequest) (any, error) {
		t.Fatal("invalid download reached ticket creation")
		return nil, nil
	}); err == nil {
		t.Fatal("accepted empty download path")
	}
}

func TestForegroundCheckSkipsExitedAndUnattachedTerminals(t *testing.T) {
	var tracker ForegroundTracker
	process := ProcessResponse{Foreground: &ProcessInfo{PID: 14, Name: "sh"}}
	if changed, followUp := tracker.Check(process, nil, nil); changed || followUp {
		t.Fatal("observed foreground without an emitter")
	}
	process.LastExit = &Exit{}
	if changed, followUp := tracker.Check(process, nil, func(string, any) {
		t.Fatal("published foreground after child exit")
	}); changed || followUp {
		t.Fatal("observed foreground after child exit")
	}
}

func TestForegroundFollowUpBounds(t *testing.T) {
	foreground := &ProcessInfo{PID: 14, Name: "sh"}
	for _, tc := range []struct {
		name   string
		exec   bool
		parent string
		want   int
	}{
		{"exec", true, "", 50},
		{"fork", false, "sh", 20},
		{"different program", false, "cat", 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tracker := ForegroundTracker{identity: foregroundIdentity{inExec: tc.exec}, readStat: func(pid int) (int, string, bool) {
				if pid == foreground.PID {
					return 13, foreground.Name, true
				}
				return 1, tc.parent, tc.parent != ""
			}}
			for i := 0; i <= tc.want; i++ {
				if got := tracker.NeedsFollowUp(foreground, i == 0); got != (i < tc.want) {
					t.Fatalf("follow-up %d = %v", i, got)
				}
			}
		})
	}
}

func TestProcessPresentation(t *testing.T) {
	if got := sanitizeArgv0("\x1b" + strings.Repeat("界", 86)); len(got) != 255 || strings.Contains(got, "\x1b") {
		t.Fatalf("sanitized argv0 = %q", got)
	}
	dir := t.TempDir()
	link := filepath.Join(dir, "cmd")
	if err := os.Symlink("/bin/sh", link); err != nil {
		t.Fatal(err)
	}
	if got := invokedPath("./cmd", dir, "/bin/sh"); got != link {
		t.Fatalf("invoked path = %q", got)
	}
	if got := invokedPath("./cmd", dir, "/bin/cat"); got != "" {
		t.Fatalf("unverified invoked path = %q", got)
	}
}

func TestProcessScriptPresentation(t *testing.T) {
	dir := t.TempDir()
	cmdline := filepath.Join(dir, "cmdline")
	script := filepath.Join(dir, "worker.py")
	if err := os.WriteFile(script, nil, 0600); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ argv, exe, want string }{
		{"python3\x00worker.py\x00not-a-script\x00", "/usr/bin/python3.12", script},
		{"python3\x00-c\x00worker.py\x00", "/usr/bin/python3", ""},
		{"cat\x00worker.py\x00", "/bin/cat", ""},
		{"python3\x00worker.py", "/usr/bin/python3", ""},
	} {
		if err := os.WriteFile(cmdline, []byte(tc.argv), 0600); err != nil {
			t.Fatal(err)
		}
		_, candidate := readProcessArgs(cmdline, tc.exe)
		if got := scriptPath(candidate, dir); got != tc.want {
			t.Errorf("script path = %q, want %q", got, tc.want)
		}
	}
}

func TestListDir(t *testing.T) {
	dir := t.TempDir()
	sub := filepath.Join(dir, "Subdir")
	if err := os.Mkdir(sub, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(sub, filepath.Join(dir, "SubLink")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(dir, "absent"), filepath.Join(dir, "SubMissing")); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(dir, "SubFile")
	if err := os.WriteFile(file, nil, 0600); err != nil {
		t.Fatal(err)
	}
	got, err := ListDir(context.Background(), dir, dir, ListDirReq{Prefix: "sub"})
	if err != nil || got.Status != "ok" || len(got.Entries) != 2 {
		t.Fatal(got, err)
	}
	for _, entry := range got.Entries {
		if entry.File || entry.Link != (entry.Name == "SubLink") {
			t.Fatal(entry)
		}
	}
	got, err = ListDir(context.Background(), dir, dir, ListDirReq{Files: true, Limit: 1})
	if err != nil || !got.Truncated || len(got.Entries) != 1 {
		t.Fatal(got, err)
	}
	got, err = ListDir(context.Background(), file, dir, ListDirReq{})
	if err != nil || got.Status != "not_dir" {
		t.Fatal(got, err)
	}
}

func TestSavedScreenRoundTrip(t *testing.T) {
	if !SnapshotsAvailable {
		t.Skip("requires Ghostty")
	}
	emu, err := NewEmulator(80, 24)
	if err != nil {
		t.Fatal(err)
	}
	defer emu.Close()
	emu.Write([]byte("saved text\x1b[31"))
	data, err := emu.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	var saved bytes.Buffer
	if err := (SavedState{Screen: data, Output: []byte("saved text"), CellWidth: 8, CellHeight: 16}).Write(&saved); err != nil {
		t.Fatal(err)
	}
	state, restored, err := DecodeSavedScreen(&saved)
	if err != nil {
		t.Fatal(err)
	}
	defer restored.Close()
	if state.CellWidth != 8 || state.CellHeight != 16 || string(state.Output) != "saved text" {
		t.Fatalf("saved screen metadata: %dx%d, %q", state.CellWidth, state.CellHeight, state.Output)
	}
	restored.Write([]byte("mred"))
	got, _, err := restored.Format(FormatReq{Format: "vt", Trim: true})
	if err != nil || !strings.Contains(got, "saved text") || !strings.Contains(got, "\x1b[38;5;1mred") {
		t.Fatalf("restored VT: %q %v", got, err)
	}
	if extra, err := RestoreEmulator(append(data, 'x')); err == nil {
		extra.Close()
		t.Fatal("accepted trailing data")
	}
}

func TestKeyEncoding(t *testing.T) {
	if !SnapshotsAvailable {
		t.Skip("requires Ghostty")
	}
	emu, err := NewEmulator(80, 24)
	if err != nil {
		t.Fatal(err)
	}
	defer emu.Close()
	check := func(in KeyInput, want string) {
		t.Helper()
		got, err := emu.EncodeKey(in)
		if got != want || err != nil {
			t.Fatalf("EncodeKey(%+v) = %q, %v; want %q", in, got, err, want)
		}
	}
	arrow := KeyInput{Key: "arrow_up"}
	check(arrow, "\x1b[A")
	emu.Write([]byte("\x1b[?1h"))
	check(arrow, "\x1bOA")
	check(KeyInput{Key: "key_c", Mods: "ctrl"}, "\x03")
	check(KeyInput{Key: "key_c", Mods: "ctrl", Action: "release"}, "")
	check(KeyInput{Key: "key_a", Mods: "shift", Consumed: "shift", Text: "A"}, "A")
	check(KeyInput{Key: "key_e", Mods: "alt+alt_side", Consumed: "alt", Text: "é"}, "é")
	emu.Write([]byte(strings.Repeat("history\r\n", 40)))
	if err := emu.ScrollViewport(-10); err != nil {
		t.Fatal(err)
	}
	if got, err := emu.PrepareKey(KeyInput{Key: "key_x", Text: "x"}); got != "x" || err != nil {
		t.Fatalf("PrepareKey = %q, %v; want x", got, err)
	}
}

func TestPointerReporting(t *testing.T) {
	if !SnapshotsAvailable {
		t.Skip("requires Ghostty")
	}
	emu, err := NewEmulator(80, 24)
	if err != nil {
		t.Fatal(err)
	}
	defer emu.Close()
	emu.Write([]byte("\x1b[?1003h\x1b[?1006h"))
	for i, x := range []int{4, 4, 5, 5} {
		got, err := emu.EncodeMouse(MouseEvent{Pointer: Pointer{X: x, Y: 2}, Action: "motion"}, 80, 24, 8, 16)
		want := []string{"\x1b[<35;5;3M", "", "\x1b[<35;6;3M", ""}[i]
		if err != nil || string(got) != want {
			t.Fatalf("motion %d: got %q, %v; want %q", i, got, err, want)
		}
	}
	wheel := WheelEvent{DeltaY: -32, DeltaMode: "pixel"}
	if got := wheel.ViewportDelta(16, 24); got != -2 {
		t.Fatalf("viewport delta = %d", got)
	}
	event, ok := wheel.MouseEvent()
	if !ok {
		t.Fatal("wheel did not produce a mouse event")
	}
	got, err := emu.EncodeMouse(event, 80, 24, 8, 16)
	if err != nil || string(got) != "\x1b[<64;1;1M" {
		t.Fatalf("wheel: got %q, %v", got, err)
	}
}

func TestPointerSelection(t *testing.T) {
	if !SnapshotsAvailable {
		t.Skip("requires Ghostty")
	}
	emu, err := NewEmulator(80, 24)
	if err != nil {
		t.Fatal(err)
	}
	defer emu.Close()
	emu.Write([]byte("abcdef"))
	for i, event := range []MouseEvent{
		{Button: "left", Action: "press"},
		{Pointer: Pointer{X: 4, Pixel: &Pixel{X: 39, Y: 8}}, Action: "motion", Buttons: map[string]bool{"left": true}},
		{Pointer: Pointer{X: 4}, Button: "left", Action: "release"},
	} {
		text, err := emu.Select(event, 80, 24, 8, 16)
		if err != nil || (i == 2 && text != "abcde") {
			t.Fatalf("event %d: got %q, %v", i, text, err)
		}
		if !emu.HasSelectionGesture() {
			t.Fatalf("event %d: expected an anchor or selection", i)
		}
	}
	emu.ClearSelection()
	if emu.HasSelectionGesture() {
		t.Fatal("gesture survived clear")
	}
	text, err := emu.Select(MouseEvent{Button: "left", Action: "release"}, 80, 24, 8, 16)
	if err != nil || text != "" {
		t.Fatalf("cleared selection: got %q, %v", text, err)
	}
	emu.Write([]byte("\r\n\x1b]8;;https://example.com\x1b\\link\x1b]8;;\x1b\\"))
	if uri := emu.HyperlinkAt(1, 1); uri != "https://example.com" {
		t.Fatalf("hyperlink = %q", uri)
	}
	click := MouseEvent{Pointer: Pointer{X: 1, Y: 1}, Button: "left", Action: "press"}
	if _, err := emu.Select(click, 80, 24, 8, 16); err != nil {
		t.Fatal(err)
	}
	click.Action = "release"
	if text, err := emu.Select(click, 80, 24, 8, 16); err != nil || text != "" {
		t.Fatalf("single click left selection: %q, %v", text, err)
	}
}

func TestPointerSelectionDoesNotCarryAcrossScreens(t *testing.T) {
	if !SnapshotsAvailable {
		t.Skip("requires Ghostty")
	}
	emu, err := NewEmulator(80, 24)
	if err != nil {
		t.Fatal(err)
	}
	defer emu.Close()
	emu.Write([]byte("primary"))
	if _, err := emu.Select(MouseEvent{Button: "left", Action: "press"}, 80, 24, 8, 16); err != nil {
		t.Fatal(err)
	}
	emu.Write([]byte("\x1b[?1049halternate"))
	move := MouseEvent{Pointer: Pointer{X: 4, Pixel: &Pixel{X: 39, Y: 8}}, Action: "motion", Buttons: map[string]bool{"left": true}}
	if _, err := emu.Select(move, 80, 24, 8, 16); err != nil {
		t.Fatal(err)
	}
	release := MouseEvent{Pointer: Pointer{X: 4}, Button: "left", Action: "release"}
	if text, err := emu.Select(release, 80, 24, 8, 16); err != nil || text != "" {
		t.Fatalf("selection from stale press = %q, %v", text, err)
	}
}

func TestClipboardEventUsesEncodedSize(t *testing.T) {
	var results Results
	text := strings.Repeat("<", 10<<10)
	event := results.StoreClipboard(text)
	if event.Text != "" || event.ID == 0 || event.Bytes != len(text) {
		t.Fatal(event.ID, event.Bytes, len(event.Text))
	}
	reply, err := results.ClipboardRead(ClipboardReadReq{ID: event.ID, MaxBytes: MaxCaptureBytes})
	if err != nil || !reply.EOF || reply.Data != text {
		t.Fatal(err, reply.EOF, len(reply.Data))
	}
}

func TestClipboardResultExpiresBeforeCaptureResult(t *testing.T) {
	dir := t.TempDir()
	results := NewResults(dir)
	defer results.Close()
	now := time.Now()
	recent, err := results.store("clipboard", "recent", now.Add(-45*time.Second))
	if err != nil {
		t.Fatal(err)
	}
	old, err := results.store("clipboard", "old", now.Add(-65*time.Second))
	if err != nil {
		t.Fatal(err)
	}
	capture, err := results.store("capture", "history", now.Add(-65*time.Second))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := results.ClipboardRead(ClipboardReadReq{ID: old}); !errors.Is(err, errResultNotFound) {
		t.Fatalf("expired clipboard read: %v", err)
	}
	if reply, err := results.ClipboardRead(ClipboardReadReq{ID: recent}); err != nil || reply.Data != "recent" {
		t.Fatalf("recent clipboard read: %q, %v", reply.Data, err)
	}
	if reply, err := results.BlobRead(BlobReadReq{ID: capture}); err != nil || reply.Data != "history" {
		t.Fatalf("same-aged capture read: %q, %v", reply.Data, err)
	}
	if files, err := os.ReadDir(dir); err != nil || len(files) != 2 {
		t.Fatalf("expired clipboard file was not removed: %v, %v", files, err)
	}
}

func TestClipboardWritesSuppressChildEcho(t *testing.T) {
	stop := make(chan struct{})
	stored := make(chan string, 2)
	writes := StartClipboardWrites(stop, func(text string) { stored <- text })
	defer func() { close(stop); writes.Wait() }()
	writes.WriteChild("child")
	read := func(want string) {
		t.Helper()
		select {
		case got := <-stored:
			if got != want {
				t.Fatalf("clipboard text = %q, want %q", got, want)
			}
		case <-time.After(time.Second):
			t.Fatalf("clipboard write %q was not stored", want)
		}
	}
	read("child")
	if writes.WriteObserved("child") {
		t.Fatal("accepted echo of a recent child write")
	}
	if !writes.WriteObserved("other") {
		t.Fatal("rejected an unrelated observation")
	}
	read("other")
}

func TestPortsResultBudget(t *testing.T) {
	var results Results
	p := PortsResp{Status: "ok", Ports: []ListeningPort{{Port: 1, PID: 1}, {Port: 2, PID: 2}},
		Processes: []PortOwner{{PID: 1, Name: "short"}, {PID: 2, Name: strings.Repeat("x", 512)}}}
	p = p.WithTimestamps(PortsResp{}, time.Now())
	limited, err := p.LimitReply(300, &results)
	if err != nil || limited.Complete() || limited.ID == 0 || len(limited.Ports) != 1 || len(limited.Processes) != 1 {
		t.Fatal(limited, err)
	}
	blob, err := results.BlobRead(BlobReadReq{ID: limited.ID})
	if err != nil || !blob.EOF {
		t.Fatal(blob, err)
	}
	var original PortsResp
	if err := json.Unmarshal([]byte(blob.Data), &original); err != nil || !original.Complete() || len(original.Ports) != 2 {
		t.Fatal(original, err)
	}
	if again, err := p.LimitReply(300, &results); err != nil || again.ID != limited.ID {
		t.Fatal(again, err)
	}
	p.Processes[1].Name += "changed"
	if changed, err := p.LimitReply(300, &results); err != nil || changed.ID == limited.ID {
		t.Fatal(changed, err)
	}
	var expired Results
	now := time.Now()
	if newID := expired.storePorts("ports", now.Add(-5*time.Minute)); expired.storePorts("ports", now) == newID {
		t.Fatal("reused expired port result")
	}
}

func TestPortFirstSeenPrecision(t *testing.T) {
	now := time.Unix(123, 456)
	port := ListeningPort{Port: 80, PID: 2}
	prev := (PortsResp{Ports: []ListeningPort{port}}).WithTimestamps(PortsResp{}, now)
	next := (PortsResp{Ports: []ListeningPort{port}}).WithTimestamps(prev, now.Add(time.Minute))
	want := time.Unix(123, 0).UTC()
	if prev.Ports[0].FirstSeen != want || next.Ports[0].FirstSeen != want {
		t.Fatalf("first seen = %v, %v; want %v", prev.Ports[0].FirstSeen, next.Ports[0].FirstSeen, want)
	}
}

func TestPortReplyEncoding(t *testing.T) {
	port := ListeningPort{Address: "127.0.0.1", Port: 8080, PID: 1, FirstSeen: time.Unix(123, 0).UTC()}
	reply := PortsResp{Status: "ok", Ports: []ListeningPort{port, port}, Processes: []PortOwner{{PID: 1, Name: "<owner>"}}}
	empty, _ := json.Marshal(PortsResp{Status: "ok", Ports: []ListeningPort{}, Processes: []PortOwner{}})
	full, _ := json.Marshal(reply)
	fit, err := reply.fitPorts(len(full) - len(empty))
	if err != nil || len(fit.Ports) != 2 || len(fit.Processes) != 1 {
		t.Fatal(fit, err)
	}
	fit, err = reply.fitPorts(len(full) - len(empty) - 1)
	if err != nil || len(fit.Ports) != 1 || len(fit.Processes) != 1 {
		t.Fatal(fit, err)
	}
}

func TestPortsChangeSkipsInitialEmptyAndUnsupported(t *testing.T) {
	empty := PortsResp{Status: "ok"}
	unsupported := PortsResp{Status: "unsupported"}
	active := PortsResp{Status: "ok", Ports: []ListeningPort{{Port: 80, PID: 2}}}
	if empty.ShouldSend(PortsResp{}) || unsupported.ShouldSend(PortsResp{}) ||
		!active.ShouldSend(PortsResp{}) || active.ShouldSend(active) || !empty.ShouldSend(active) {
		t.Fatal("unexpected ports change decision")
	}
}

func TestPortsSentTracksLastPublishedSnapshot(t *testing.T) {
	var sent portsSent
	empty := PortsResp{Status: "ok", Ports: []ListeningPort{}}
	active := PortsResp{Status: "ok", Ports: []ListeningPort{{Port: 80, PID: 2}}}
	unsupported := PortsResp{Status: "unsupported"}
	for _, step := range []struct {
		reply PortsResp
		want  bool
	}{
		{empty, false}, {active, true}, {active, false}, {unsupported, true},
		{unsupported, false}, {empty, true}, {unsupported, false}, {empty, false},
	} {
		if got := sent.shouldSend(step.reply); got != step.want {
			t.Fatalf("shouldSend(%+v) = %t, want %t", step.reply, got, step.want)
		}
	}
}

func TestPortChangeRequestsCoalesceWhenEmitterIsReady(t *testing.T) {
	watch := PortWatch{hints: make(chan struct{}, 1)}
	watch.RequestChange(nil)
	if len(watch.hints) != 0 {
		t.Fatal("queued port change without an emitter")
	}
	for range 2 {
		watch.RequestChange(func(string, any) {})
	}
	if len(watch.hints) != 1 {
		t.Fatal("port change requests did not coalesce")
	}
}

func TestPortReadDoesNotConsumeChange(t *testing.T) {
	var watch PortWatch
	watch.sent.valid = true
	watch.sent.hadPorts = true
	done := make(chan struct{})
	close(done)
	ctx := context.Background()
	if got := watch.Reply(ctx, done, 0); !got.Complete() || len(got.Ports) != 0 {
		t.Fatal(got)
	}
	changes := 0
	for range 2 {
		watch.PublishChange(ctx, done, 0, func(result PortsResp) {
			changes++
			if !result.Complete() || len(result.Ports) != 0 {
				t.Fatal(result)
			}
		})
	}
	if changes != 1 {
		t.Fatalf("published %d changes, want 1", changes)
	}
}

func TestDescribePortOwners(t *testing.T) {
	ports := []ListeningPort{{PID: 2}, {PID: 1}, {PID: 2}}
	table := map[int]ProcessEntry{2: {ProcessInfo: ProcessInfo{PID: 2, Name: "listener", UID: 20}}}
	previous := []PortOwner{{PID: 2, Name: "listener", UID: 20, Cwd: "/first-seen"}}
	owners := describePortOwners(context.Background(), ports, table, previous)
	if len(owners) != 1 || owners[0] != previous[0] {
		t.Fatalf("owners = %+v", owners)
	}
}
