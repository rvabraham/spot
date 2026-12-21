package http

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"slices"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/creack/pty"
	"github.com/mattn/go-runewidth"
	"github.com/rvabraham/spot/server/blocks/terminal"
	"github.com/rvabraham/spot/server/internal/netapi"
	"github.com/rvabraham/spot/server/internal/programresume/trust"
	"github.com/rvabraham/spot/server/internal/server"
	"github.com/rvabraham/spot/server/internal/session"
	"github.com/rvabraham/spot/server/sdk/apitypes"
)

const terminalCaptureLimit = 32 << 10

type terminalBlock struct {
	id                    apitypes.BlockID
	pty                   *os.File
	ptyProcess            *terminal.PTYProcess
	cmd                   *exec.Cmd
	done                  chan struct{}
	lifetime              terminal.Lifetime
	inputActivity         terminal.InputActivity
	mu                    sync.Mutex
	output                []byte
	wraps                 terminalWraps
	exit                  *terminalExit
	emulator              terminal.Emulator
	started               time.Time
	mux                   *terminal.OutputMux
	reader                *terminal.PTYReader
	closed                bool
	focused               bool
	owner                 string
	desired               terminal.DesiredSizes
	theme                 []byte
	defaultTheme          []byte
	themes                []terminalDesiredTheme
	cellWidth, cellHeight int
	uploads               terminalUploads
	reports               terminalReports
	clipboardStop         chan struct{}
	ports                 terminal.PortWatch
	foreground            terminal.ForegroundTracker
	foregroundTimer       *terminal.ForegroundTimer
	stopForegroundWatch   context.CancelFunc
	watchedForeground     int
	emit                  func(string, any)
	cwd                   string
	home                  string
	results               terminal.Results
	resumePolicy          func() *trust.Policy
	stopResumePolicy      func()
	resumeRedetect        terminal.ResumeRedetectTimer
	resumeJob             *terminal.ResumeJobWatcher
}

type terminalDesired = terminal.DesiredSize

// ? Track printable text and CR/LF, not VT cursor movements or resize reflow.
type terminalWraps struct {
	columns, rows int
	column        int
	scanned       int
	soft          []int
}

func (w *terminalWraps) appendOutput(output, chunk []byte) []byte {
	if len(chunk) >= terminalCaptureLimit {
		output = output[:0]
		w.scanned, w.column, w.soft = 0, 0, nil
		chunk = chunk[len(chunk)-terminalCaptureLimit:]
	}
	if overflow := len(output) + len(chunk) - terminalCaptureLimit; overflow > 0 {
		copy(output, output[overflow:])
		output = output[:len(output)-overflow]
		w.scanned = max(0, w.scanned-overflow)
		keep := w.soft[:0]
		for _, at := range w.soft {
			if at > overflow {
				keep = append(keep, at-overflow)
			}
		}
		w.soft = keep
	}
	output = append(output, chunk...)
	for w.scanned < len(output) {
		r, size := rune(output[w.scanned]), 1
		if r >= utf8.RuneSelf {
			pending := output[w.scanned:]
			if !utf8.FullRune(pending) {
				break
			}
			r, size = utf8.DecodeRune(pending)
		}
		switch r {
		case '\r', '\n':
			w.column = 0
		case '\b':
			w.column = max(0, w.column-1)
		case '\t':
			w.column = min(w.columns, (w.column/8+1)*8)
		default:
			width := 0
			if r >= utf8.RuneSelf {
				width = runewidth.RuneWidth(r)
			} else if r >= ' ' && r < 0x7f {
				width = 1
			}
			if width > 0 {
				if w.column != 0 && w.column+width > w.columns {
					w.soft = append(w.soft, w.scanned)
					w.column = 0
				}
				w.column += width
			}
		}
		w.scanned += size
	}
	return output
}

func (w *terminalWraps) capture(output []byte, unwrap bool) []byte {
	var text bytes.Buffer
	if !unwrap {
		start := 0
		for _, at := range w.soft {
			text.Write(output[start:at])
			text.WriteByte('\n')
			start = at
		}
		output = output[start:]
	}
	text.Write(output)
	return bytes.ReplaceAll(text.Bytes(), []byte("\r\n"), []byte("\n"))
}

type terminalExit = terminal.Exit

func TerminalCreator() session.Option {
	return TerminalCreatorWithExecutable("")
}

func TerminalCreatorWithExecutable(executable string) session.Option {
	return TerminalCreatorWithConfig(&terminal.Creator{RexExecutable: executable})
}

func TerminalCreatorWithConfig(creator *terminal.Creator) session.Option {
	api, err := creator.DescribeAPI(server.WireHelpSchema())
	return func(sess *session.Session) error {
		if err != nil {
			return err
		}
		factory := func(ctx context.Context, record session.BlockRecord) (session.BlockImplementation, error) {
			return startTerminal(ctx, sess, record, creator)
		}
		return session.WithCreators(session.NewCreator(terminal.Name, factory, creator.Describe(), creator.Flavors(), api).WithRestore(factory))(sess)
	}
}

func startTerminal(ctx context.Context, sess *session.Session, record session.BlockRecord, creator *terminal.Creator) (session.BlockImplementation, error) {
	var cmd *exec.Cmd
	var options terminal.ShellOptions
	var home string
	var fallback *exec.Cmd
	var resumeJob *terminal.ResumeJobWatcher
	defer func() { resumeJob.RemoveTempDir() }()
	var emu terminal.Emulator
	var state terminal.SavedState
	var err error
	agent := func() string { return forwardedAgent(sess) }
	if record.TerminalState != nil {
		saved := record.TerminalState
		cmd, options, home, err = creator.RestoreServerTerminal(record.Flavor, record.Options, saved.CWD, saved.Size.Cols, saved.Size.Rows)
		if err == nil && len(saved.Resume) != 0 {
			var resume terminal.SavedResume
			if json.Unmarshal(saved.Resume, &resume) == nil {
				if planned, job := creator.PlanResume(&resume, cmd, options); planned != cmd {
					fallback, cmd, resumeJob = cmd, planned, job
				}
			}
		}
	} else if len(record.Snapshot) == 0 {
		cmd, options, home, err = creator.Create(record.Flavor, record.Options, agent)
	} else {
		state, emu, err = terminal.DecodeSavedScreen(bytes.NewReader(record.Snapshot))
		if err == nil {
			cols, rows := emu.Grid()
			if err = validateTerminalArea(cols, rows); err == nil {
				width, height := uint32(state.CellWidth), uint32(state.CellHeight)
				cmd, options, home, err = creator.Restore(record.Flavor, record.Options, terminal.ResizeReq{
					Columns: uint32(cols), Rows: uint32(rows), Width: &width, Height: &height,
				}, agent)
				if err == nil && creator.RestoringServerState {
					var planned *exec.Cmd
					planned, resumeJob = creator.PlanResume(state.Resume, cmd, options)
					if planned != cmd {
						fallback, cmd = cmd, planned
					}
				}
			}
			if err != nil {
				emu.Close()
			}
		}
	}
	if err != nil {
		return nil, err
	}
	var resumeKey [32]byte
	if _, err := rand.Read(resumeKey[:]); err != nil {
		if len(record.Snapshot) != 0 {
			emu.Close()
		}
		return nil, err
	}
	resumeToken := hex.EncodeToString(resumeKey[:])
	cmd.Env = append(cmd.Env, "OSC7577_TOKEN="+resumeToken)
	columns, rows, width, height := 80, 24, 8, 16
	if size := options.Size; size != nil {
		columns, rows = int(size.Columns), int(size.Rows)
		width, height = size.CellSize(width, height)
	}
	if err := validateTerminalArea(columns, rows); err != nil {
		if len(record.Snapshot) != 0 {
			emu.Close()
		}
		return nil, err
	}
	if len(record.Snapshot) == 0 {
		emu, err = terminal.NewEmulator(columns, rows)
		if err != nil {
			return nil, err
		}
		if err == nil && options.Size != nil {
			err = emu.Resize(columns, rows, width, height)
		}
	}
	if err != nil {
		emu.Close()
		return nil, err
	}
	size := terminalWinsize(columns, rows, width, height)
	process, err := creator.StartPTYProcess(cmd, size, record.BlockID)
	if err != nil && fallback != nil {
		resumeJob.RemoveTempDir()
		resumeJob = nil
		cmd = fallback
		cmd.Env = append(cmd.Env, "OSC7577_TOKEN="+resumeToken)
		process, err = creator.StartPTYProcess(cmd, size, record.BlockID)
	}
	if err != nil {
		emu.Close()
		return nil, err
	}
	b := &terminalBlock{id: record.BlockID, pty: process.Input, ptyProcess: process, cmd: cmd, done: make(chan struct{}), wraps: terminalWraps{columns: columns, rows: rows},
		emulator: emu, cellWidth: width, cellHeight: height, cwd: cmd.Dir, home: home,
		resumePolicy: creator.ProgramResumePolicy, resumeJob: resumeJob}
	b.started = time.Now()
	b.reader = process.Reader
	file := process.Input
	resumeJob = nil
	b.results = terminal.NewResults(creator.StateDir)
	b.reports.clipboard = terminal.NewResults(creator.StateDir)
	b.output = b.wraps.appendOutput(nil, state.Output)
	b.reports.reply = func(reply string) { _, _ = io.WriteString(file, reply) }
	b.reports.owner = b.foreground.Current
	b.reports.forgetForeground = func(pid int) {
		b.foreground.Forget(pid)
		b.scheduleForeground()
	}
	b.defaultTheme, _ = options.Theme.Sequence()
	if len(b.defaultTheme) != 0 {
		b.applyTheme(b.defaultTheme)
	}
	b.foregroundTimer = terminal.NewForegroundTimer(func() { b.checkForeground(ctx) })
	b.emit = func(kind string, payload any) {
		raw, _ := json.Marshal(payload)
		sess.PublishBlockEvent(record.BlockID, terminal.Name, kind, raw)
	}
	b.stopResumePolicy = b.reports.resume.Start(resumeToken, creator.SubscribeResumePolicy, b.scheduleForeground)
	b.clipboardStop = make(chan struct{})
	b.reports.writes = terminal.StartClipboardWrites(b.clipboardStop, func(text string) {
		b.mu.Lock()
		defer b.mu.Unlock()
		b.emit("clipboard_written", b.reports.clipboard.StoreClipboard(text))
	})
	go b.collect(ctx)
	b.ports.Start(ctx, b.scanPortsChanged)
	b.foregroundTimer.Schedule()
	if options.InitialInput != "" {
		go func() { _, _ = io.WriteString(file, options.InitialInput) }()
	}
	return b, nil
}

func (b *terminalBlock) outputMux() *terminal.OutputMux {
	if b.mux == nil {
		b.mux = b.emulator.NewOutputMux(func(p []byte) {
			b.output = b.wraps.appendOutput(b.output, p)
		}, func(step func()) {
			b.mu.Lock()
			defer b.mu.Unlock()
			step()
		}, b.reader.Park)
	}
	return b.mux
}

func (b *terminalBlock) collect(ctx context.Context) {
	defer close(b.done)
	defer b.ptyProcess.Close()
	b.mu.Lock()
	output := b.outputMux()
	b.mu.Unlock()
	_ = output.ReadPTYOutput(b.reader, func(p []byte, write func() error) error {
		b.ports.NoteActivity()
		b.mu.Lock()
		defer b.mu.Unlock()
		b.reports.consume(p, b.emit)
		return write()
	}, func(reply []byte) { _, _ = b.pty.Write(reply) })
	err := b.ptyProcess.Wait()
	b.resumeJob.ShellExited()
	b.ports.End()
	b.foregroundTimer.Stop()
	b.resumeRedetect.Stop()
	if b.stopResumePolicy != nil {
		b.stopResumePolicy()
	}
	exit := terminal.ChildExit(b.cmd.ProcessState.ExitCode(), err)
	b.mu.Lock()
	b.exit = exit
	b.outputMux().Complete(terminal.ChildExitedAPC{ExitCode: exit.Code, Error: exit.Error, Runtime: time.Since(b.started)})
	b.forgetForegroundWatch()
	b.updateForeground(nil, nil)
	b.reports.resume.CheckOwners(b.emit)
	b.reports.status.RemoveInProgress("foreground", b.emit)
	b.mu.Unlock()
	terminal.PublishExit(ctx, exit, b.emit)
}

func (b *terminalBlock) Close() error {
	return b.lifetime.Close(func() {
		b.mu.Lock()
		defer b.mu.Unlock()
		b.closed = true
		b.resumeRedetect.Stop()
		b.forgetForegroundWatch()
		b.outputMux().Close()
	}, b.foregroundTimer, b.uploads.close, func() {
		_ = b.cmd.Process.Kill()
		b.reader.Close()
	}, b.done, &b.ports, func() {
		close(b.clipboardStop)
		b.reports.writes.Wait()
		b.mu.Lock()
		defer b.mu.Unlock()
		b.results.Close()
		b.reports.clipboard.Close()
		b.emulator.Close()
	})
}

func (b *terminalBlock) readPorts(ctx context.Context) terminal.PortsResp {
	return b.ports.Reply(ctx, b.done, b.cmd.Process.Pid)
}

func (b *terminalBlock) scanPortsChanged(ctx context.Context) {
	if ctx.Err() == nil && b.emit != nil {
		b.scheduleForeground()
		b.ports.PublishChange(ctx, b.done, b.cmd.Process.Pid, b.publishPorts)
	}
}

func (b *terminalBlock) publishPorts(result terminal.PortsResp) {
	if b.emit == nil {
		return
	}
	b.mu.Lock()
	event, err := result.BoundedReply(&b.results)
	b.mu.Unlock()
	if err == nil {
		b.emit("ports_changed", event)
	}
}

func (b *terminalBlock) Snapshot(ctx context.Context, dst io.Writer) error {
	if !terminal.SnapshotsAvailable {
		return nil
	}
	var process terminal.ProcessResponse
	var policy *trust.Policy
	if b.resumePolicy != nil {
		policy = b.resumePolicy()
		if policy.Enabled() {
			process = b.process(ctx)
		}
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return err
	}
	if b.closed {
		return session.ErrBlockNotFound
	}
	var resume *terminal.SavedResume
	if b.exit == nil && process.Foreground != nil && terminal.ForegroundGroup(b.pty) == process.ForegroundGroup {
		resume = b.reports.resume.Pick(process, policy)
	}
	return terminal.SaveScreenWithResume(dst, b.outputMux().Peek, b.output, b.cellWidth, b.cellHeight, resume)
}

func (b *terminalBlock) TerminalState(clean bool) *session.TerminalState {
	var process terminal.ProcessResponse
	var policy *trust.Policy
	if clean && b.resumePolicy != nil {
		policy = b.resumePolicy()
		if policy.Enabled() {
			process = b.process(context.Background())
		}
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.closed {
		return nil
	}
	state := &session.TerminalState{Version: 1, CWD: b.cwd, Theme: json.RawMessage(`{}`)}
	state.Size.Cols, state.Size.Rows = b.wraps.columns, b.wraps.rows
	if b.exit == nil && process.Foreground != nil && terminal.ForegroundGroup(b.pty) == process.ForegroundGroup {
		if resume := b.reports.resume.Pick(process, policy); resume != nil {
			state.Resume, _ = json.Marshal(resume)
		}
	}
	return state
}

func (b *terminalBlock) BlockInput(_ context.Context, kind string, payload json.RawMessage) error {
	return terminal.DispatchInput(kind, payload, func(args terminal.KeyInput) (bool, error) {
		b.inputActivity.Note()
		b.ports.NoteActivity()
		text, err := func() (string, error) {
			b.mu.Lock()
			defer b.mu.Unlock()
			if b.closed {
				return "", session.ErrBlockNotFound
			}
			if err := b.outputMux().Wake(); err != nil {
				return "", err
			}
			return b.emulator.PrepareKey(args)
		}()
		if err != nil || text == "" {
			return true, err
		}
		return true, terminal.WriteKey(b.pty, text, b.scheduleForeground)
	}, func(text string) error {
		b.inputActivity.Note()
		b.ports.NoteActivity()
		return b.paste(text)
	}, b.focus, func(event terminal.MouseEvent) error {
		b.inputActivity.Note()
		b.ports.NoteActivity()
		return b.mouse(event)
	}, func(event terminal.WheelEvent) error {
		b.inputActivity.Note()
		b.ports.NoteActivity()
		return b.wheel(event)
	})
}

func (b *terminalBlock) mouse(event terminal.MouseEvent) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.closed {
		return session.ErrBlockNotFound
	}
	if err := b.outputMux().Wake(); err != nil {
		return err
	}
	if !b.emulator.MouseTracking() || event.Modifiers()&1 != 0 || b.emulator.HasSelectionGesture() {
		text, err := b.emulator.Select(event, b.wraps.columns, b.wraps.rows, b.cellWidth, b.cellHeight)
		if err == nil && text != "" && b.emit != nil {
			b.emit("selection_copied", b.results.StoreSelection(text))
		} else if err == nil && event.Action == "release" && event.Button == "left" && b.emit != nil {
			if uri := b.emulator.HyperlinkAt(event.X, event.Y); uri != "" {
				b.emit("url_clicked", map[string]string{"url": uri})
			}
		}
		return err
	}
	return b.mouseLocked(event)
}

func (b *terminalBlock) mouseLocked(event terminal.MouseEvent) error {
	data, err := b.emulator.EncodeMouse(event, b.wraps.columns, b.wraps.rows, b.cellWidth, b.cellHeight)
	if err != nil {
		return err
	}
	return terminal.WriteMouse(b.pty, data, b.scheduleForeground)
}

func (b *terminalBlock) wheel(event terminal.WheelEvent) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.closed {
		return session.ErrBlockNotFound
	}
	if err := b.outputMux().Wake(); err != nil {
		return err
	}
	if b.emulator.MouseTracking() {
		if mouse, ok := event.MouseEvent(); ok {
			return b.mouseLocked(mouse)
		}
		return nil
	}
	return b.emulator.ScrollViewport(event.ViewportDelta(b.cellHeight, b.wraps.rows))
}

func (b *terminalBlock) focus(action string) error {
	return terminal.WriteFocus(b.pty, action, func(focused bool) (bool, bool) {
		b.mu.Lock()
		defer b.mu.Unlock()
		if b.closed || focused == b.focused {
			return false, false
		}
		if b.outputMux().Wake() != nil {
			return false, false
		}
		b.focused = focused
		return true, b.emulator.Mode(1004)
	}, b.scheduleForeground)
}

func (b *terminalBlock) paste(text string) error {
	return terminal.WritePaste(b.pty, text, func() (bool, error) {
		b.mu.Lock()
		defer b.mu.Unlock()
		if b.closed {
			return false, session.ErrBlockNotFound
		}
		if err := b.outputMux().Wake(); err != nil {
			return false, err
		}
		bracketed := b.emulator.Mode(2004)
		b.emulator.ClearSelection()
		return bracketed, nil
	}, b.scheduleForeground)
}

func (b *terminalBlock) SessionEvent(_ context.Context, event apitypes.SessionEventPayload) {
	changed, ok := event.(apitypes.BlockOwnerChanged)
	if !ok {
		return
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.closed || b.owner == changed.Owner {
		return
	}
	b.owner = changed.Owner
	nextTheme := b.defaultTheme
	for _, theme := range b.themes {
		if b.owner == "" || theme.client == b.owner {
			nextTheme = theme.vt
			break
		}
	}
	if !slices.Equal(b.theme, nextTheme) {
		b.applyTheme(nextTheme)
	}
	cols, rows := b.wraps.columns, b.wraps.rows
	width, height := b.cellWidth, b.cellHeight
	if desired, ok := b.desired.ForOwner(b.owner); ok {
		cols, rows = desired.Columns, desired.Rows
		req := terminal.ResizeReq{Width: desired.Width, Height: desired.Height}
		width, height = req.CellSize(width, height)
	}
	_ = b.applyResize(cols, rows, width, height)
}

func terminalWinsize(cols, rows, width, height int) *pty.Winsize {
	return &pty.Winsize{Cols: uint16(cols), Rows: uint16(rows),
		X: uint16(min(65535, int64(cols)*int64(width))), Y: uint16(min(65535, int64(rows)*int64(height)))}
}

func (b *terminalBlock) applyResize(cols, rows, width, height int) error {
	record := terminal.ResizeAPC{Cols: cols, Rows: rows, CellWidth: width, CellHeight: height, Owner: b.owner}
	return b.outputMux().Resize(record, func() error {
		if err := b.ptyProcess.Resize(terminalWinsize(cols, rows, width, height)); err != nil {
			return err
		}
		if err := b.emulator.Resize(cols, rows, width, height); err != nil {
			return err
		}
		b.wraps.columns, b.wraps.rows = cols, rows
		b.cellWidth, b.cellHeight = width, height
		if b.emit != nil {
			b.emit("size_changed", terminal.SizeChanged(cols, rows, width, height))
		}
		return nil
	})
}

func validateTerminalArea(columns, rows int) error {
	if terminal.SnapshotsAvailable && int64(columns)*int64(rows) > 1<<20 {
		return &netapi.InvalidRequestError{Err: fmt.Errorf("invalid terminal grid")}
	}
	return nil
}

func (b *terminalBlock) CallAPI(ctx context.Context, method string, args json.RawMessage) (any, error) {
	switch method {
	case "upload_begin":
		return terminal.UploadBeginAPI(ctx, args, b.beginUpload)
	case "download_begin":
		return terminal.DownloadBeginAPI(ctx, args, b.beginDownload)
	case "set_theme":
		return decodeMethod(b.setTheme)(ctx, args)
	case "list_dir":
		return decodeMethod(b.listDirectory)(ctx, args)
	case "ports":
		ports := b.readPorts(ctx)
		b.mu.Lock()
		defer b.mu.Unlock()
		return ports.BoundedReply(&b.results)
	case "program_resume_records":
		var process terminal.ProcessResponse
		var policy *trust.Policy
		if b.resumePolicy != nil {
			policy = b.resumePolicy()
			if policy.Enabled() {
				process = b.process(ctx)
			}
		}
		b.mu.Lock()
		defer b.mu.Unlock()
		return b.reports.resume.RecordsAPI(ctx, args, process, policy)
	case "pwd", "title", "clipboard_read", "program_status", "modes", "input_mode", "clear", "reset", "blob_read":
		return b.terminalState(ctx, method, args)
	case "resize":
		var in terminal.ResizeReq
		if err := json.Unmarshal(args, &in); err != nil {
			return nil, &netapi.InvalidRequestError{Err: err}
		}
		if err := in.Validate(); err != nil {
			return nil, &netapi.InvalidRequestError{Err: err}
		}
		cols, rows := int(in.Columns), int(in.Rows)
		if err := validateTerminalArea(cols, rows); err != nil {
			return nil, err
		}
		b.mu.Lock()
		defer b.mu.Unlock()
		if b.closed {
			return nil, session.ErrBlockNotFound
		}
		if scope, _ := ctx.Value(connectionKey{}).(*connectionScope); scope != nil {
			if !b.desired.Request(scope.id, b.owner, in) {
				return struct{}{}, nil
			}
		}
		width, height := in.CellSize(b.cellWidth, b.cellHeight)
		return struct{}{}, b.applyResize(cols, rows, width, height)
	case "size":
		b.mu.Lock()
		defer b.mu.Unlock()
		return b.desired.Reply(b.wraps.columns, b.wraps.rows, b.cellWidth, b.cellHeight, b.resizeOwner()), nil
	case "process":
		return b.process(ctx), nil
	case "input":
		return b.writeBatch(args)
	case "drop":
		return b.drop(args)
	case "write":
		reply, err := terminal.WriteAPI(b.pty, args)
		if err == nil {
			b.scheduleForeground()
		}
		return reply, err
	case "format":
		var in terminal.FormatReq
		if err := json.Unmarshal(args, &in); err != nil {
			return nil, err
		}
		if err := in.Validate(); err != nil {
			return nil, &netapi.InvalidRequestError{Err: err}
		}
		b.mu.Lock()
		defer b.mu.Unlock()
		if err := b.outputMux().Wake(); err != nil {
			return nil, err
		}
		return in.Capture(&b.results, b.emulator.Format, func(unwrap bool) []byte {
			text := b.wraps.capture(b.output, unwrap)
			if scope, _ := ctx.Value(connectionKey{}).(*connectionScope); scope != nil &&
				scope.apiRevision >= PreviewRevision && (in.Format == "" || in.Format == "text") {
				text = bytes.TrimRight(text, "\n")
			}
			return text
		}, b.theme)
	}
	return nil, &session.MethodNotFoundError{Method: method}
}

func (b *terminalBlock) writeBatch(args json.RawMessage) (any, error) {
	var request struct {
		Parts json.RawMessage `json:"parts"`
	}
	if err := netapi.DecodeArgs(args, &request); err != nil {
		return nil, err
	}
	if len(request.Parts) == 0 {
		return nil, &netapi.CodeError{Code: "bad_request", Err: fmt.Errorf("validating input: validating root: required: missing properties: [\"parts\"]")}
	}
	var parts []terminal.InputPart
	decoder := json.NewDecoder(bytes.NewReader(request.Parts))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&parts); err != nil {
		return nil, &netapi.InvalidRequestError{Err: err}
	}
	encoded, err := func() (string, error) {
		b.mu.Lock()
		defer b.mu.Unlock()
		if b.closed {
			return "", session.ErrBlockNotFound
		}
		text, err := terminal.EncodeInput(parts, b.emulator.Mode(2004), b.emulator.EncodeKey)
		if err != nil {
			return "", &netapi.CodeError{Code: "bad_request", Err: fmt.Errorf("invalid input: %w", err)}
		}
		if text != "" {
			if err := b.outputMux().Wake(); err != nil {
				return "", err
			}
			b.emulator.ClearSelection()
		}
		return text, nil
	}()
	if err != nil {
		return nil, err
	}
	if encoded != "" {
		b.inputActivity.Note()
		b.ports.NoteActivity()
		defer b.scheduleForeground()
	}
	return (terminal.WriteReq{Data: encoded}).WriteToTerminal(b.pty)
}

func (b *terminalBlock) process(ctx context.Context) terminal.ProcessResponse {
	b.mu.Lock()
	exit := b.exit
	b.mu.Unlock()
	if exit != nil || b.cmd == nil {
		return terminal.DescribeProcess(ctx, 0, 0, b.home, exit)
	}
	return terminal.DescribeProcess(ctx, b.cmd.Process.Pid, terminal.ForegroundGroup(b.pty), b.home, exit)
}

func (b *terminalBlock) updateForeground(info *terminal.ProcessInfo, ancestors []terminal.ProcessInfo) bool {
	return b.foreground.Publish(info, ancestors, b.reports.status, b.emit)
}

func (b *terminalBlock) scheduleForeground() {
	terminal.RequestProcessChanged(b.foregroundTimer, b.emit)
}

func (b *terminalBlock) checkForeground(ctx context.Context) {
	process := b.process(ctx)
	var policy *trust.Policy
	if b.resumePolicy != nil {
		policy = b.resumePolicy()
	}
	b.mu.Lock()
	var changed, followUp bool
	if !b.closed && b.exit == nil && b.emit != nil {
		b.resumeJob.ForegroundChecked()
		b.reports.resume.CheckOwners(b.emit)
		if b.pty != nil && terminal.ForegroundGroup(b.pty) == process.ForegroundGroup {
			b.reports.resume.Redetect(process, policy, b.emit)
		}
		changed, followUp = b.foreground.Check(process, b.reports.status, b.emit)
		pid := 0
		if process.Foreground != nil && process.Foreground.PID != b.cmd.Process.Pid {
			pid = process.Foreground.PID
		}
		if pid != b.watchedForeground {
			b.forgetForegroundWatch()
			if pid != 0 {
				var watchCtx context.Context
				watchCtx, b.stopForegroundWatch = context.WithCancel(ctx)
				b.watchedForeground = pid
				terminal.WatchProcessExit(watchCtx, pid, b.scheduleForeground)
			}
		}
	}
	b.mu.Unlock()
	if changed {
		b.ports.RequestChange(b.emit)
		b.requestProgramResumeDetect(policy)
	}
	if followUp {
		b.scheduleForeground()
	}
}

func (b *terminalBlock) requestProgramResumeDetect(policy *trust.Policy) {
	b.resumeRedetect.RequestDetect(policy, b.resumePolicy, b.scheduleForeground)
}

func (b *terminalBlock) forgetForegroundWatch() {
	if b.stopForegroundWatch != nil {
		b.stopForegroundWatch()
		b.stopForegroundWatch = nil
	}
	b.watchedForeground = 0
}
