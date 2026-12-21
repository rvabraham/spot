package sshtunnel

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestPrintedSSHDiagnostics(t *testing.T) {
	cause := errors.New("child exited")
	err := &StoppedError{Destination: "fixture", Err: cause, Stderr: []string{
		"Warning: Permanently added a host", "Connection timed out during banner exchange",
		"Connection to fixture port 22 timed out", "", "  useful diagnostic  ",
	}}
	if !errors.Is(err, cause) || err.Error() != cause.Error() {
		t.Fatal(err)
	}
	if got := PrintedBlock(PrintedLines(fmt.Errorf("wrapped: %w", err)), "  "); got != "ssh printed:\n  useful diagnostic" {
		t.Fatal(got)
	}
	diagnosed := &Error{Detail: "fixture: headline", Stderr: []string{"other", "headline"}}
	if got := PrintedLines(diagnosed); !slices.Equal(got, []string{"other"}) {
		t.Fatal(got)
	}
	lines := make([]string, 12)
	for i := range lines {
		lines[i] = fmt.Sprint(i)
	}
	if got := CleanLines(lines); !slices.Equal(got, lines[2:]) {
		t.Fatal(got)
	}
	if got := CleanLines([]string{strings.Repeat("x", 2100)}); len(got) != 1 || len(got[0]) != 2000 {
		t.Fatal("diagnostics exceeded the display limit")
	}
}

func TestClassifySSHDiagnostics(t *testing.T) {
	for _, tt := range []struct {
		lines []string
		kind  Kind
	}{
		{[]string{"Connection closed by UNKNOWN port 65535"}, Connect},
		{[]string{"channel 0: open failed: connect failed", "Connection closed by UNKNOWN port 65535"}, Forward},
	} {
		kind, detail := classifyStderr(tt.lines)
		err := &Error{Kind: kind, Detail: detail, Stderr: tt.lines}
		if !errors.Is(err, &Error{Kind: tt.kind}) || err.DroppedBeforeLogin() != (tt.kind == Connect) {
			t.Fatalf("diagnostic: %+v", err)
		}
	}
	if err := (&Error{Stderr: []string{"Connection to fixture port 22 timed out"}}); !err.LoginTimedOut() {
		t.Fatal("expected timeout")
	}
}

func TestSSHDiscovery(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "ssh")
	if err := os.WriteFile(file, []byte("#!/bin/sh\nexit 0\n"), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir)
	if got, err := FindSSH(); err != nil || got != file {
		t.Fatal(got, err)
	}
	t.Setenv("PATH", "")
	if info, err := os.Stat("/usr/bin/ssh"); err == nil && !info.IsDir() {
		if got, err := FindSSH(); err != nil || got != "/usr/bin/ssh" {
			t.Fatal(got, err)
		}
	}
	for _, path := range []string{dir, filepath.Join(dir, "missing")} {
		_, err := (Command{Destination: "fixture", SSHPath: path, Args: []string{"test"}}).normalized()
		var sshErr *Error
		if !errors.As(err, &sshErr) || sshErr.Kind != NotInstalled {
			t.Fatal(err)
		}
	}
}

func TestCommandRunStreamsAndRetainsStderrTail(t *testing.T) {
	path := filepath.Join(t.TempDir(), "ssh")
	script := `#!/bin/sh
printf 'output'
i=0
while [ "$i" -lt 40 ]; do printf 'line %s\n' "$i" >&2; i=$((i+1)); done
printf 'last' >&2
exit 22
`
	if err := os.WriteFile(path, []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	watch := &recordLogin{}
	c := Command{Destination: "fixture", SSHPath: path, Args: []string{"test"}, LoginWatcher: watch}
	var stdout, stderr bytes.Buffer
	err := c.Run(context.Background(), nil, &stdout, &stderr)
	var remote *RemoteError
	if !errors.As(err, &remote) || remote.ExitCode != 22 || len(remote.Stderr) != 32 || remote.Stderr[0] != "line 9" || remote.Stderr[31] != "last" {
		t.Fatal(err)
	}
	if stdout.String() != "output" || !strings.HasPrefix(stderr.String(), "line 0\n") {
		t.Fatal(stdout.String(), stderr.String())
	}
	if len(watch.lines) != 41 || watch.lines[40] != "last" || len(watch.ends) != 1 || watch.ends[0] != err {
		t.Fatal(watch)
	}
}

func TestCommandPromptModes(t *testing.T) {
	path := filepath.Join(t.TempDir(), "ssh")
	script := "#!/bin/sh\nprintf '%s\\n' \"$*\" \"${SSH_ASKPASS_REQUIRE-}\" \"${SSH_ASKPASS-}\" \"${SPOT_ASKPASS_FIXTURE-}\"\n"
	if err := os.WriteFile(path, []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("SSH_ASKPASS", "")
	t.Setenv("SSH_ASKPASS_REQUIRE", "")
	c := Command{Destination: "fixture", SSHPath: path, Args: []string{"test"}}
	for _, tt := range []struct {
		prompt Prompt
		mode   string
		env    string
	}{
		{nil, "yes", "\n\n\n"},
		{TerminalPrompt{}, "no", "\n\n\n"},
		{AskpassPrompt{Program: "/fixture/askpass", Env: []string{"SPOT_ASKPASS_FIXTURE=enabled"}}, "no", "force\n/fixture/askpass\nenabled\n"},
	} {
		c.Prompt = tt.prompt
		out, err := c.Output(context.Background(), nil, nil)
		if err != nil || string(out) != "-T -o BatchMode="+tt.mode+" -- fixture 'test'\n"+tt.env {
			t.Fatal(string(out), err)
		}
	}
}

type recordLogin struct {
	lines []string
	ends  []error
}

func (r *recordLogin) Line(line string) { r.lines = append(r.lines, line) }
func (r *recordLogin) End(err error)    { r.ends = append(r.ends, err) }

func TestLoginWatchEndsOnce(t *testing.T) {
	observer := &recordLogin{}
	watch := &loginWatch{w: observer}
	if !watch.watching() {
		t.Fatal("not watching before end")
	}
	watch.end(nil)
	watch.line("discard")
	watch.end(errors.New("late"))
	if watch.watching() || len(observer.lines) != 0 || len(observer.ends) != 1 || observer.ends[0] != nil {
		t.Fatal(observer)
	}
}

func TestCommandDial(t *testing.T) {
	local := filepath.Join(t.TempDir(), "ssh")
	if err := os.WriteFile(local, []byte("#!/bin/sh\ncat\nprintf 'fixture failure\\n' >&2\nexit 23\n"), 0700); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	conn, err := (Command{SSHPath: local, Destination: "fixture", Args: []string{"fixture"}}).Dial(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	if err := conn.SetDeadline(time.Now().Add(time.Second)); err != nil {
		t.Fatal(err)
	}
	if _, err := io.WriteString(conn, "hello"); err != nil {
		t.Fatal(err)
	}
	if err := conn.(interface{ CloseWrite() error }).CloseWrite(); err != nil {
		t.Fatal(err)
	}
	data, err := io.ReadAll(conn)
	var remote *RemoteError
	if string(data) != "hello" || !errors.As(err, &remote) || remote.ExitCode != 23 || conn.RemoteAddr().String() != "fixture" {
		t.Fatalf("%q %v", data, err)
	}
}
