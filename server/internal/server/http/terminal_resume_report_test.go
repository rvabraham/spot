package http

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/rvabraham/spot/server/blocks/terminal"
	"github.com/rvabraham/spot/server/internal/programresume/trust"
	"github.com/rvabraham/spot/server/internal/session"
	"github.com/rvabraham/spot/server/sdk/apitypes"
)

func TestProgramResumePolicyReloadNotifiesLiveSubscribers(t *testing.T) {
	store, _, err := NewSessionControl(func(*http.Request) bool { return true })
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	config := filepath.Join(t.TempDir(), "rex.lua")
	store.SetConfigPath(config, nil)
	var enabled []bool
	stop := store.SubscribeProgramResumePolicy(func() {
		enabled = append(enabled, store.ProgramResumePolicy().CanDetect())
	})
	defer stop()
	for _, source := range []string{
		`rex.set("resume.trust.sleep", {command={"/bin/sleep", "60"}, detect=true})`,
		`rex.set("resume.trust.sleep", false)`,
	} {
		if err := os.WriteFile(config, []byte(source), 0600); err != nil {
			t.Fatal(err)
		}
		raw, err := store.reloadConfig(context.Background(), struct{}{})
		if err != nil || len(raw.(configReloadResult).Diagnostics) != 0 {
			t.Fatalf("reload: %v, %v", raw, err)
		}
	}
	stop()
	if _, err := store.reloadConfig(context.Background(), struct{}{}); err != nil {
		t.Fatal(err)
	}
	if len(enabled) != 2 || !enabled[0] || enabled[1] {
		t.Fatalf("subscriber observed %v", enabled)
	}
}

func TestTrustedTerminalResumesForegroundProgram(t *testing.T) {
	if !terminal.SnapshotsAvailable {
		t.Skip("requires Ghostty")
	}
	dir := t.TempDir()
	dir, err := filepath.EvalSymlinks(dir)
	if err != nil {
		t.Fatal(err)
	}
	resumeDir := filepath.Join(dir, "restore")
	if err := os.Mkdir(resumeDir, 0700); err != nil {
		t.Fatal(err)
	}
	policy, err := trust.Compile([]trust.Rule{{Name: "sleep", Command: []string{"/bin/sleep", "60"}, Dirs: []string{dir}}})
	if err != nil {
		t.Fatal(err)
	}
	var current atomic.Pointer[trust.Policy]
	current.Store(policy)
	creator := &terminal.Creator{ResumePolicy: current.Load}
	sess, err := session.New(TerminalCreatorWithConfig(creator), session.WithSnapshotDecoder(func(_ context.Context, data []byte) error {
		_, err := terminal.ReadSavedState(data)
		return err
	}))
	if err != nil {
		t.Fatal(err)
	}
	defer sess.Close()
	ctx := context.Background()
	opts, _ := json.Marshal(terminal.ShellOptions{Shell: "none", Command: []string{"/bin/sleep", "60"}, CWD: dir})
	record := session.BlockRecord{BlockID: apitypes.NewBlockID(), CreatorName: terminal.Name, Flavor: terminal.ShellFlavor, Options: opts}
	block, err := sess.RegisterBlock(ctx, record)
	if err != nil {
		t.Fatal(err)
	}
	var snapshot bytes.Buffer
	err = sess.WithBlockImplementation(block.ID(), func(impl session.BlockImplementation) error {
		b := impl.(*terminalBlock)
		b.mu.Lock()
		body := fmt.Sprintf("pid=%d:time=%d:argv=%s,%s:cwd=%s", b.cmd.Process.Pid, time.Now().Unix(),
			base64.StdEncoding.EncodeToString([]byte("sleep")), base64.StdEncoding.EncodeToString([]byte("60")),
			base64.StdEncoding.EncodeToString([]byte(resumeDir)))
		signature := sha256.Sum256([]byte(body + ":" + b.reports.resume.Token))
		pid := b.reports.resume.Apply(fmt.Sprintf("%s:mac=%x", body, signature))
		b.mu.Unlock()
		if pid == 0 {
			return fmt.Errorf("signed foreground report was rejected")
		}
		reply, err := b.CallAPI(ctx, "program_resume_records", nil)
		if err != nil {
			return err
		}
		items := reply.(terminal.ResumeRecords).Records
		if len(items) != 1 || !items[0].Chosen || !items[0].Trusted ||
			len(items[0].ReportedCommand) != 2 || items[0].ReportedCommand[0] != "sleep" ||
			len(items[0].Command) != 2 || items[0].Command[0] != "/bin/sleep" {
			return fmt.Errorf("trusted foreground report not identified in readback")
		}
		return b.Snapshot(ctx, &snapshot)
	})
	if err != nil {
		t.Fatal(err)
	}
	state, err := terminal.ReadSavedState(snapshot.Bytes())
	if err != nil || state.Resume == nil || state.Resume.Rule != "sleep" || state.Resume.Dir != resumeDir {
		t.Fatalf("trusted report not selected: %v", err)
	}
	record.Snapshot = snapshot.Bytes()
	record.Options = json.RawMessage(`{"shell":"none","command":["/bin/cat"]}`)
	for _, tc := range []struct {
		startup bool
		allowed bool
		want    string
	}{
		{false, true, "/bin/cat"},
		{true, false, "/bin/cat"},
		{true, true, "/bin/sleep"},
	} {
		creator.RestoringServerState = tc.startup
		if tc.allowed {
			current.Store(policy)
		} else {
			current.Store(nil)
		}
		record.BlockID = apitypes.NewBlockID()
		restored, err := sess.RegisterBlock(ctx, record)
		if err != nil {
			t.Fatal(err)
		}
		err = sess.WithBlockImplementation(restored.ID(), func(impl session.BlockImplementation) error {
			b := impl.(*terminalBlock)
			if b.cmd.Path != tc.want || b.cmd.Process == nil {
				return fmt.Errorf("expected a running %s", tc.want)
			}
			if tc.want == "/bin/sleep" && (b.cmd.Dir != resumeDir || b.cmd.Args[1] != "60" || b.cmd.Process.Pid == os.Getpid()) {
				return fmt.Errorf("incorrect restored process context")
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
}

func TestDetectedTerminalResumeRequiresCurrentDetectRule(t *testing.T) {
	ctx := context.Background()
	rule := trust.Rule{Name: "sleep", Command: []string{"/bin/sleep", "60"}, Detect: true}
	policy, err := trust.Compile([]trust.Rule{rule})
	if err != nil {
		t.Fatal(err)
	}
	creator := &terminal.Creator{ResumePolicy: func() *trust.Policy { return policy }}
	sess, err := session.New(TerminalCreatorWithConfig(creator))
	if err != nil {
		t.Fatal(err)
	}
	defer sess.Close()
	opts, _ := json.Marshal(terminal.ShellOptions{Shell: "none", Command: rule.Command, CWD: "/"})
	block, err := sess.RegisterBlock(ctx, session.BlockRecord{BlockID: apitypes.NewBlockID(), CreatorName: terminal.Name, Flavor: terminal.ShellFlavor, Options: opts})
	if err != nil {
		t.Fatal(err)
	}
	err = sess.WithBlockImplementation(block.ID(), func(impl session.BlockImplementation) error {
		rec, err := impl.(*terminalBlock).CallAPI(ctx, "program_resume_records", nil)
		if err != nil {
			return err
		}
		got := rec.(terminal.ResumeRecords).Records
		if len(got) != 1 || got[0].Source != "detected" || !got[0].Chosen {
			return fmt.Errorf("unexpected detection: %+v", got)
		}
		saved := &terminal.SavedResume{Rule: rule.Name, Command: rule.Command, Dir: "/", Detected: true}
		rule.Detect = false
		disabled, err := trust.Compile([]trust.Rule{rule})
		if err != nil {
			return err
		}
		fallback := exec.Command("/bin/cat")
		if saved.CommandForRestore(disabled, fallback) != fallback {
			return fmt.Errorf("disabled detection still restores saved program")
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

func TestTerminalResumeRecordsAPI(t *testing.T) {
	b := new(terminalBlock)
	for _, args := range []string{"", "{}"} {
		got, err := b.CallAPI(context.Background(), "program_resume_records", []byte(args))
		if err != nil || got.(terminal.ResumeRecords).Records == nil || len(got.(terminal.ResumeRecords).Records) != 0 {
			t.Fatalf("resume records for %q: %+v, %v", args, got, err)
		}
	}
	for _, args := range []string{`{"extra":true}`, "[]", "{} {}"} {
		if _, err := b.CallAPI(context.Background(), "program_resume_records", []byte(args)); err == nil {
			t.Errorf("accepted invalid arguments %q", args)
		}
	}
}

func TestTerminalResumeReports(t *testing.T) {
	r := terminalReports{resume: terminal.ResumeReports{Token: "fixture-token"}}
	body := fmt.Sprintf("pid=123:time=%d:argv=L2Jpbi9jYXQ=", time.Now().Unix())
	validMAC := sha256.Sum256([]byte(body + ":fixture-token"))
	invalidMAC := sha256.Sum256([]byte(body + ":wrong-token"))
	var events []string
	var forgotten []int
	r.forgetForeground = func(pid int) { forgotten = append(forgotten, pid) }
	emit := func(name string, payload any) {
		events = append(events, name)
		change := payload.(terminal.ResumeChanged)
		if change.Reason != "report" || len(change.Records) != 1 || len(change.Records[0].Command) != 0 {
			t.Fatalf("resume event: %+v", change)
		}
	}
	for _, signature := range [][32]byte{invalidMAC, validMAC, validMAC} {
		r.consume([]byte(fmt.Sprintf("\x1b]7577;%s:mac=%x\x1b\\", body, signature)), emit)
	}
	records := r.resume.Records().Records
	if len(forgotten) != 1 || forgotten[0] != 123 {
		t.Fatalf("invalidated foreground observations: %v", forgotten)
	}
	if len(events) != 1 || events[0] != "program_resume_changed" || len(records) != 1 {
		t.Fatal(events, records)
	}
	record := records[0]
	if record.Program != "cat" || record.Owner.PID != 123 || len(record.Command) != 1 || record.Command[0] != "/bin/cat" {
		t.Fatal(record)
	}
}

func TestTerminalResumeReportSyntaxAndClear(t *testing.T) {
	r := terminalReports{resume: terminal.ResumeReports{Token: "fixture-token"}}
	now := time.Now().Unix()
	events := 0
	send := func(fields string, upperMAC bool, reason string) {
		t.Helper()
		mac := sha256.Sum256([]byte(fields + ":fixture-token"))
		format := "\x1b]7577;%s:mac=%x\x1b\\"
		if upperMAC {
			format = "\x1b]7577;%s:mac=%X\x1b\\"
		}
		r.consume([]byte(fmt.Sprintf(format, fields, mac)), func(name string, payload any) {
			events++
			change := payload.(terminal.ResumeChanged)
			if name != "program_resume_changed" || change.Reason != reason || reason == "" || len(change.Records) != 0 {
				t.Fatalf("unexpected resume event: %s %+v", name, change)
			}
		})
	}
	body := fmt.Sprintf("pid=123:time=%d", now-1)
	for _, fields := range []string{
		body + ":argv=Li9jYXQ=",
		body + ":argv=L2Jpbi9jYXQ=:Bad=value",
		body + ":argv=L2Jpbi9jYXQ=:future=two words",
		fmt.Sprintf("pid=0123:time=%d:argv=L2Jpbi9jYXQ=", now-1),
	} {
		send(fields, false, "")
	}
	send(body+":argv=L2Jpbi9jYXQ=", true, "")
	if got := r.resume.Records(); len(got.Records) != 0 {
		t.Fatalf("malformed reports accepted: %+v", got)
	}
	body += ":argv=L2Jpbi9jYXQ=:future=value"
	mac := sha256.Sum256([]byte(body + ":fixture-token"))
	if r.resume.Apply(fmt.Sprintf("%s:mac=%x", body, mac)) != 123 {
		t.Fatal("well-formed extension was rejected")
	}
	send(fmt.Sprintf("pid=123:time=%d:clear=1", now), false, "clear")
	if got := r.resume.Records(); len(got.Records) != 0 || events != 1 {
		t.Fatalf("clear: records=%+v events=%d", got, events)
	}
	body = fmt.Sprintf("pid=124:time=%d:argv=L2Jpbi9jYXQ=", now)
	mac = sha256.Sum256([]byte(body + ":fixture-token"))
	if r.resume.Apply(fmt.Sprintf("%s:mac=%x", body, mac)) != 124 {
		t.Fatal("well-formed report was rejected")
	}
	send(fmt.Sprintf("pid=124:time=%d:argv=Li9jYXQ=", now-1), false, "")
	send(body+":need=future", true, "")
	if got := r.resume.Records(); len(got.Records) != 1 {
		t.Fatal("stale or unauthenticated reports removed the record")
	}
	send(body+":need=future", false, "rejected")
	if got := r.resume.Records(); len(got.Records) != 0 || events != 2 {
		t.Fatalf("rejection: records=%+v events=%d", got, events)
	}
}
