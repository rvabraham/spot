package install

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/rvabraham/spot/server/internal/sshtunnel"
)

type fakeRemote struct {
	os       string
	steps    []string
	checkErr error
	info     HostInfo
}

func TestRemoteResultDecoding(t *testing.T) {
	installed, err := (RemoteResult{Install: json.RawMessage(`{"manager":"systemd","server_pid":42,"written":["spot.socket"]}`)}).Result()
	if err != nil || installed.Manager != "systemd" || installed.ServerPID != 42 || !slices.Equal(installed.Written, []string{"spot.socket"}) {
		t.Fatalf("%+v %v", installed, err)
	}
	removed, err := (RemoteRemoveResult{Uninstall: json.RawMessage(`{"disabled":true,"linger_on":true}`)}).Result()
	if err != nil || !removed.Disabled || !removed.LingerOn {
		t.Fatalf("%+v %v", removed, err)
	}
	if _, err := (RemoteRemoveResult{Uninstall: json.RawMessage("{")}).Result(); err == nil {
		t.Fatal("malformed removal accepted")
	}
	if msg := (&UnsupportedError{OS: "darwin"}).Error(); msg != `Error: Run "spot server start" for a server that runs until the machine restarts. spot server install, which starts one at boot, is not supported on macOS yet` {
		t.Fatal(msg)
	}
}

func (f *fakeRemote) Discover(context.Context, string) (HostInfo, error) {
	f.steps = append(f.steps, "discover")
	info := f.info
	info.OS = f.os
	if info.UserSpot == "" {
		info.UserSpot = "/home/test/spot"
	}
	return info, nil
}
func (f *fakeRemote) Install(_ context.Context, _ string, _ HostInfo, method Method, channel string, script []byte, _ io.Writer) (string, json.RawMessage, error) {
	f.steps = append(f.steps, string(method), channel, string(script))
	return "/home/test/spot", json.RawMessage("{}"), nil
}
func (f *fakeRemote) CheckServer(context.Context, string, string, bool) (*RemoteServer, error) {
	f.steps = append(f.steps, "verify")
	return &RemoteServer{HostID: "fixture"}, f.checkErr
}
func (f *fakeRemote) Remove(context.Context, string, HostInfo, io.Writer) (json.RawMessage, error) {
	f.steps = append(f.steps, "remove")
	return json.RawMessage("{}"), nil
}

func TestApplyAndRemoveRemote(t *testing.T) {
	web := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = io.WriteString(w, "fixture") }))
	defer web.Close()
	ctx := context.Background()
	runner := &fakeRemote{os: "Linux"}
	options := RemoteOptions{Channel: "stable", ScriptURL: web.URL, Ask: func(prompt string) (bool, error) { runner.steps = append(runner.steps, prompt); return true, nil }}
	result, err := ApplyRemote(ctx, runner, "fixture", options)
	if err != nil || result.Server == nil || result.Server.HostID != "fixture" {
		t.Fatalf("apply = %+v, %v", result, err)
	}
	if !slices.Equal(runner.steps, []string{"discover", "Update Spot on fixture?", "user", "stable", "fixture", "verify"}) {
		t.Fatal(runner.steps)
	}
	runner.steps = nil
	if _, err := RemoveRemote(ctx, runner, "fixture", options); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(runner.steps, []string{"discover", "Remove Spot on fixture?", "remove"}) {
		t.Fatal(runner.steps)
	}
	runner.checkErr = errors.New("fixture incompatible")
	if _, err := ApplyRemote(ctx, runner, "fixture", options); !errors.Is(err, runner.checkErr) {
		t.Fatal(err)
	}
}

func TestRemoteRejectionDoesNotMutate(t *testing.T) {
	runner := &fakeRemote{os: "Linux"}
	if _, err := ApplyRemote(context.Background(), runner, "fixture", RemoteOptions{}); !errors.Is(err, ErrDeclined) {
		t.Fatal(err)
	}
	if !slices.Equal(runner.steps, []string{"discover"}) {
		t.Fatal(runner.steps)
	}
	runner.os = "Darwin"
	var unsupported *RemoteUnsupportedError
	if _, err := RemoveRemote(context.Background(), runner, "fixture", RemoteOptions{}); !errors.As(err, &unsupported) {
		t.Fatal(err)
	}
}

func TestDarwinRemoteUserUpdate(t *testing.T) {
	web := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = io.WriteString(w, "fixture") }))
	defer web.Close()
	runner := &fakeRemote{os: "Darwin", info: HostInfo{UserSpot: "/Users/test/.local/bin/spot"}}
	result, err := ApplyRemote(context.Background(), runner, "fixture", RemoteOptions{
		Channel: "preview", ScriptURL: web.URL,
		Ask: func(prompt string) (bool, error) { runner.steps = append(runner.steps, prompt); return true, nil },
	})
	if err != nil || result.Method != User || result.Server == nil || result.Server.HostID != "fixture" {
		t.Fatalf("apply = %+v, %v", result, err)
	}
	if !slices.Equal(runner.steps, []string{"discover", "Update Spot on fixture?", "user", "preview", "fixture", "verify"}) {
		t.Fatal(runner.steps)
	}
	runner.steps = nil
	_, err = ApplyRemote(context.Background(), runner, "fixture", RemoteOptions{Package: true})
	if err == nil || !strings.Contains(err.Error(), "not supported on macOS") || !slices.Equal(runner.steps, []string{"discover"}) {
		t.Fatal(err, runner.steps)
	}
}

func TestSSHHostProbeParsing(t *testing.T) {
	host, err := parseHostInfo([]byte("banner\nos=Linux\nuid=1000\nuser=test\nspot=/bin/spot\nuser_spot=/home/test/.local/bin/spot\n"))
	if err != nil || host.OS != "Linux" || host.UID != 1000 || host.Spot != "/bin/spot" || host.UserSpot != "/home/test/.local/bin/spot" {
		t.Fatalf("%+v %v", host, err)
	}
	if quoted := quoteArg("can't"); quoted != "'can'\"'\"'t'" {
		t.Fatal(quoted)
	}
	if _, err := (&SSHRunner{SSHPath: "unused"}).CheckServer(context.Background(), "fixture", "spot", false); err == nil {
		t.Fatal("untrusted executable path accepted")
	}
}

func TestSSHRunnerReportsUserInstall(t *testing.T) {
	file := filepath.Join(t.TempDir(), "ssh")
	script := `#!/bin/sh
for arg; do cmd=$arg; done
case "$cmd" in
  "'sh' '-s' '--' '--user' '--channel' 'preview'") cat >/dev/null;;
  *'os=%s'*) printf 'os=Linux\nuid=1000\nuser=test\nuser_spot=/home/test/.local/bin/spot\n';;
  "'/home/test/.local/bin/spot' 'server' 'install' '--json'") printf '{"units":"written"}';;
  *) exit 2;;
esac
`
	if err := os.WriteFile(file, []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	runner := SSHRunner{SSHPath: file}
	exe, raw, err := runner.Install(context.Background(), "fixture", HostInfo{}, User, "preview", []byte("fixture"), io.Discard)
	if err != nil || exe != "/home/test/.local/bin/spot" || string(raw) != `{"units":"written"}` {
		t.Fatalf("install = %q, %s, %v", exe, raw, err)
	}
}

func TestSpotPackageSource(t *testing.T) {
	t.Setenv("SPOT_PAGES_BASE_URL", "")
	t.Setenv("SPOT_RELEASE_BASE_URL", "")
	t.Setenv("SPOT_PACKAGE_HOST", "")
	if got := DefaultScriptURL(); got != "https://rvabraham.github.io/spot/install.sh" {
		t.Fatalf("unexpected default package URL: %s", got)
	}
	t.Setenv("SPOT_PACKAGE_HOST", "packages.example.org")
	if got := DefaultScriptURL(); got != "https://packages.example.org/spot/install.sh" {
		t.Fatalf("unexpected package URL: %s", got)
	}
	t.Setenv("SPOT_RELEASE_BASE_URL", "http://mirror.test/releases/download/")
	if got := DefaultScriptURL(); got != "http://mirror.test/releases/download/channel-stable/install.sh" {
		t.Fatalf("unexpected mirror URL: %s", got)
	}
	t.Setenv("SPOT_PAGES_BASE_URL", "http://mirror.test/spot/")
	if got := DefaultScriptURL(); got != "http://mirror.test/spot/install.sh" {
		t.Fatalf("unexpected Pages mirror URL: %s", got)
	}
}

func TestApplyRemoteRejectsIncompatibleInstallBeforeConsent(t *testing.T) {
	for _, tt := range []struct {
		info    HostInfo
		pkg     bool
		message string
	}{
		{HostInfo{UID: 1000}, true, "needs sudo"},
		{HostInfo{Spot: "/usr/bin/spot"}, false, "already has the Spot package (/usr/bin/spot)"},
	} {
		runner := &fakeRemote{os: "Linux", info: tt.info}
		_, err := ApplyRemote(context.Background(), runner, "fixture", RemoteOptions{
			Package: tt.pkg,
			Ask:     func(string) (bool, error) { t.Fatal("prompted for an incompatible install"); return false, nil },
		})
		if err == nil || !strings.Contains(err.Error(), tt.message) || !slices.Equal(runner.steps, []string{"discover"}) {
			t.Fatal(err, runner.steps)
		}
	}
}

func TestSSHRunnerStatusAndRemoteFailure(t *testing.T) {
	file := filepath.Join(t.TempDir(), "ssh")
	script := `#!/bin/sh
for arg; do cmd=$arg; done
case "$cmd" in
  "'sh' '-c' "*"'spot-verify' '/bin/spot' 'false'")
    case "$cmd" in *'server status --autostart=false --json'*) printf '{"host_id":"fixture"}';; *) exit 22;; esac;;
  "'sh' '-c' "*"'spot-verify' '/bin/other-spot' 'true'")
    case "$cmd" in *'/spot/server.sock'*'server status --autostart=false --json'*) printf 'unexpected command\n' >&2; exit 23;; *) exit 22;; esac;;
  *) printf 'unexpected command\n' >&2; exit 23;;
esac
`
	if err := os.WriteFile(file, []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	r := SSHRunner{SSHPath: file}
	s, err := r.CheckServer(context.Background(), "fixture", "/bin/spot", false)
	if err != nil || s.HostID != "fixture" {
		t.Fatalf("%+v %v", s, err)
	}
	_, err = r.CheckServer(context.Background(), "fixture", "/bin/other-spot", true)
	var remote *sshtunnel.RemoteError
	if !errors.As(err, &remote) || remote.ExitCode != 23 || len(remote.Stderr) != 1 || remote.Stderr[0] != "unexpected command" {
		t.Fatal(err)
	}
}

func TestRemoteMessage(t *testing.T) {
	err := &sshtunnel.RemoteError{Stderr: []string{"banner", "Error: installation failed", "last line"}}
	if got := remoteMessage(err); got != "installation failed" {
		t.Fatal(got)
	}
	if got := remoteMessage(&sshtunnel.RemoteError{ExitCode: 23, Destination: "fixture"}); !strings.HasSuffix(got, "status 23") {
		t.Fatal(got)
	}
}

func TestSSHRunnerStagesPackageInstaller(t *testing.T) {
	for _, fail := range []bool{false, true} {
		name := "success"
		if fail {
			name = "install failure"
		}
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			t.Setenv("INSTALL_FIXTURE_DIR", dir)
			if fail {
				t.Setenv("INSTALL_FIXTURE_FAIL", "yes")
			} else {
				t.Setenv("INSTALL_FIXTURE_FAIL", "no")
			}
			file := filepath.Join(dir, "ssh")
			script := `#!/bin/sh
for arg; do cmd=$arg; done
case "$cmd" in
  "'sh' '-c' "*mktemp*) cat >"$INSTALL_FIXTURE_DIR/staged" && printf '/tmp/staged fixture\n';;
  "'/usr/bin/sudo' '-n' '--' 'sh' '/tmp/staged fixture' '--package' '--channel' 'preview'")
    test "$(cat "$INSTALL_FIXTURE_DIR/staged")" = script || exit 22
    if [ "$INSTALL_FIXTURE_FAIL" = yes ]; then
      printf 'Error: installation failed\n' >&2
      exit 23
    fi;;
  "'sh' '-c' "*uname*) printf 'os=Linux\nuid=1000\nspot=/opt/spot\n';;
  "'/opt/spot' 'server' 'install' '--json'") printf '{"socket":"listening"}';;
  "'rm' '-f' '--' '/tmp/staged fixture'") rm "$INSTALL_FIXTURE_DIR/staged";;
  *) exit 24;;
esac
`
			if err := os.WriteFile(file, []byte(script), 0700); err != nil {
				t.Fatal(err)
			}
			r := SSHRunner{SSHPath: file}
			exe, report, err := r.Install(context.Background(), "fixture", HostInfo{UID: 1000, Sudo: "/usr/bin/sudo"}, Package, "preview", []byte("script"), nil)
			if fail {
				var remote *sshtunnel.RemoteError
				if !errors.As(err, &remote) || remote.ExitCode != 23 || !strings.Contains(err.Error(), "installation failed") {
					t.Fatal(err)
				}
				if !strings.Contains(err.Error(), "the Spot installer failed on fixture with exit status 23") {
					t.Fatal(err)
				}
			} else if err != nil || exe != "/opt/spot" || string(report) != `{"socket":"listening"}` {
				t.Fatal(exe, string(report), err)
			}
			if _, err := os.Stat(filepath.Join(dir, "staged")); !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("staging file not removed: %v", err)
			}
		})
	}
}
