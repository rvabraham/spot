package http

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/rvabraham/spot/server/blocks/terminal"
	"github.com/rvabraham/spot/server/internal/netapi"
)

type terminalReports struct {
	state                byte
	body                 []byte
	pwd, title           string
	pwdOwner, titleOwner *terminal.ProcessRef
	progressActive       bool
	clipboard            terminal.Results
	writes               *terminal.ClipboardWrites
	status               terminal.ProgramStatusStore
	reply                func(string)
	owner                func() *terminal.ProcessRef
	forgetForeground     func(int)
	resume               terminal.ResumeReports
	lastBell, lastTitle  time.Time
}

func (r *terminalReports) consume(p []byte, emit func(string, any)) {
	r.consumeAt(p, emit, time.Now())
}

func (r *terminalReports) consumeAt(p []byte, publish func(string, any), now time.Time) {
	emit := func(kind string, payload any) {
		var last *time.Time
		switch kind {
		case "bell":
			last = &r.lastBell
		case "title_changed":
			last = &r.lastTitle
		}
		if last != nil {
			if now.Sub(*last) < 100*time.Millisecond {
				return
			}
			*last = now
		}
		publish(kind, payload)
	}
	for _, b := range p {
		switch r.state {
		case 0:
			switch b {
			case 7:
				terminal.ReportBell(emit)
			case 27:
				r.state = 1
			}
		case 1:
			switch b {
			case ']':
				r.body = r.body[:0]
				r.state = 2
			case 'c':
				terminal.ReportReset(r.status, &r.pwd, &r.pwdOwner, emit)
				r.state = 0
			case 27:
			default:
				r.state = 0
			}
		case 2:
			switch b {
			case 7:
				r.report(string(r.body), emit)
				r.state = 0
			case 27:
				r.state = 3
			default:
				if len(r.body) < 64<<10 {
					r.body = append(r.body, b)
				} else {
					r.state = 0
				}
			}
		case 3:
			if b == '\\' {
				r.report(string(r.body), emit)
				r.state = 0
			} else if b == ']' {
				r.body = r.body[:0]
				r.state = 2
			} else {
				r.state = 0
			}
		}
	}
}

func (r *terminalReports) report(body string, emit func(string, any)) {
	code, v, _ := strings.Cut(body, ";")
	switch code {
	case "7577":
		r.resume.HandleReport(v, emit, r.forgetForeground)
	case "0", "2":
		terminal.ReportTitle(&r.title, &r.titleOwner, v, r.currentOwner(), emit)
	case "7":
		terminal.ReportPwd(&r.pwd, &r.pwdOwner, v, r.currentOwner(), emit)
	case "52":
		_, data, ok := strings.Cut(v, ";")
		if !ok {
			return
		}
		if decoded, err := base64.StdEncoding.DecodeString(data); err == nil && utf8.Valid(decoded) {
			if r.writes != nil {
				r.writes.WriteChild(string(decoded))
			} else {
				emit("clipboard_written", r.clipboard.StoreClipboard(string(decoded)))
			}
		}
	case "777":
		if v, ok := strings.CutPrefix(v, "notify;"); ok {
			terminal.ReportNotification(v, emit)
		}
	case "9":
		if v, ok := strings.CutPrefix(v, "4;"); ok {
			terminal.ReportProgress(&r.progressActive, v, emit)
		}
	case "133":
		terminal.ReportPrimaryPrompt(r.status, v, emit)
	case "7501":
		if v == "?" && r.reply != nil {
			r.reply(terminal.ProgramStatusQueryReply)
			return
		}
		if owner := terminal.ReportProgramStatus(&r.status, v, r.owner, emit); owner != nil && r.forgetForeground != nil {
			r.forgetForeground(owner.PID)
		}
	}
}

func (r *terminalReports) currentOwner() *terminal.ProcessRef {
	if r.owner == nil {
		return nil
	}
	return r.owner()
}

func (b *terminalBlock) terminalState(_ context.Context, method string, args json.RawMessage) (any, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	switch method {
	case "pwd":
		return terminal.PwdReply(b.reports.pwd, b.reports.pwdOwner), nil
	case "title":
		return terminal.TitleReply(b.reports.title, b.reports.titleOwner), nil
	case "clear", "reset":
		if err := b.outputMux().Wake(); err != nil {
			return nil, err
		}
		b.emulator.ClearSelection()
		b.output = nil
		b.wraps = terminalWraps{columns: b.wraps.columns, rows: b.wraps.rows}
		write := func(sequence []byte) {
			b.emulator.Write(sequence)
			b.outputMux().PublishBytes(sequence)
		}
		if method == "reset" {
			terminal.ReportReset(b.reports.status, &b.reports.pwd, &b.reports.pwdOwner, b.emit)
			terminal.Reset(write)
		} else {
			terminal.Clear(write)
		}
		return struct{}{}, nil
	case "modes":
		return b.outputMux().PeekModes(func() any { return b.emulator.Modes() })
	case "input_mode":
		return terminal.InputMode(b.pty)
	case "program_status":
		return b.reports.status.Records(), nil
	case "blob_read", "clipboard_read":
		var in terminal.BlobReadReq
		if len(args) > 0 {
			if err := json.Unmarshal(args, &in); err != nil {
				return nil, err
			}
		}
		if method == "clipboard_read" {
			req := terminal.ClipboardReadReq(in)
			if err := req.Validate(); err != nil {
				return nil, &netapi.InvalidRequestError{Err: err}
			}
			out, err := b.reports.clipboard.ClipboardRead(req)
			return captureResult(out, err)
		}
		if err := in.Validate(); err != nil {
			return nil, &netapi.InvalidRequestError{Err: err}
		}
		out, err := b.results.BlobRead(in)
		return captureResult(out, terminal.BlobReadError(b.id.String(), in, err))
	}
	return nil, errors.New("not_supported: terminal state unavailable")
}

func captureResult(out terminal.CaptureResult, err error) (any, error) {
	if err != nil {
		return nil, err
	}
	return map[string]any{"id": out.ID, "data": out.Data, "total": out.Total, "eof": out.EOF}, nil
}

func (b *terminalBlock) listDirectory(ctx context.Context, in terminal.ListDirReq) (any, error) {
	return terminal.ListDir(ctx, b.resolveProcessPath(ctx, in.Path), b.home, in)
}

func (b *terminalBlock) resolveProcessPath(ctx context.Context, path string) string {
	dir := b.cwd
	if !filepath.IsAbs(path) && path != "~" && !strings.HasPrefix(path, "~/") {
		process := b.process(ctx)
		dir = terminal.WorkingDir(process.Foreground, process.Child, b.home, dir)
	}
	return terminal.ResolvePath(path, dir, b.home)
}

func (b *terminalBlock) beginDownload(ctx context.Context, in terminal.DownloadRequest) (any, error) {
	scope, _ := ctx.Value(connectionKey{}).(*connectionScope)
	if scope == nil || scope.data == nil {
		return nil, errors.New("data-capable control connection required")
	}
	path := b.resolveProcessPath(ctx, in.Path)
	info, err := os.Stat(path)
	if err != nil {
		return nil, err
	}
	out, unchanged, err := terminal.DownloadMetadata(path, info, in.IfNoneMatch)
	if err != nil || unchanged {
		return out, err
	}
	ticket, err := scope.data.issue(dataTicket{owner: scope.id, ref: in.Ref, ttl: fileTicketTTL, ownerCtx: scope.ctx, download: func(ctx context.Context, stream io.Writer) error {
		return terminal.SendDownload(stream, path, info)
	}})
	if err != nil {
		return nil, err
	}
	out["ticket"], out["expires_in_ms"] = ticket, int64(fileTicketTTL/time.Millisecond)
	return out, nil
}
