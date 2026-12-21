package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/rvabraham/spot/server/internal/devicepair"
	"github.com/rvabraham/spot/server/internal/localendpoint"
	control "github.com/rvabraham/spot/server/internal/server/http"
	"github.com/rvabraham/spot/server/internal/session"
	"github.com/spf13/cobra"
)

func TestAppRun(t *testing.T) {
	var out bytes.Buffer
	app := App{IO: IO{Stdout: &out}}
	if err := app.Run(context.Background(), "spot", []string{"version", "--json"}); err != nil {
		t.Fatal(err)
	}
	var version versionInfo
	if err := json.Unmarshal(out.Bytes(), &version); err != nil || version.Revision != control.PreviewRevision {
		t.Fatalf("version: %s, error: %v", out.String(), err)
	}
}

func TestInternalAutostartStatus(t *testing.T) {
	t.Setenv("SPOT_AUTOSTART", "false")
	for _, tc := range []struct {
		args []string
		want string
	}{
		{nil, "{\"autostart\":false}\n"},
		{[]string{"--autostart=true"}, "{\"autostart\":true}\n"},
	} {
		var out bytes.Buffer
		app := App{IO: IO{Stdout: &out}}
		err := app.Run(context.Background(), "spot", append(tc.args, "__internal", "autostart-status", "--json"))
		if err != nil || out.String() != tc.want {
			t.Fatalf("args %v: got %q, error %v; want %q", tc.args, out.String(), err, tc.want)
		}
	}
}

func TestTailscaleCommands(t *testing.T) {
	var request tailscaleEnableOptions
	srv := httptest.NewServer(control.Control{
		Authorize: func(*http.Request) bool { return true },
		Methods: map[string]control.Method{
			"server.status": func(_ context.Context, _ json.RawMessage) (any, error) {
				return json.RawMessage(`{"tailscale":{"state":"running","https":{"state":"available","url":"https://demo.tail.test"}}}`), nil
			},
			"server.tailscale.enable": func(_ context.Context, raw json.RawMessage) (any, error) {
				var input tailscaleEnableOptions
				if err := json.Unmarshal(raw, &input); err != nil {
					return nil, err
				}
				if input.Hostname != request.Hostname || input.AuthKey != request.AuthKey || input.AllowTailnetMembers != request.AllowTailnetMembers || input.Outbound != request.Outbound {
					return nil, errors.New("unexpected enable options")
				}
				return json.RawMessage(`{"tailscale":{"state":"starting"}}`), nil
			},
			"server.tailscale.disable": func(_ context.Context, _ json.RawMessage) (any, error) {
				return json.RawMessage(`{"tailscale":{"state":"disabled"}}`), nil
			},
		},
	})
	defer srv.Close()
	run := func(input string, args ...string) (string, error) {
		var out bytes.Buffer
		app := App{IO: IO{Stdin: strings.NewReader(input), Stdout: &out}}
		err := app.Run(context.Background(), "spot", append([]string{"-S", srv.URL, "server", "tailscale"}, args...))
		return out.String(), err
	}
	request = tailscaleEnableOptions{Hostname: "test-rex", AuthKey: "fixture-value", AllowTailnetMembers: true}
	request.Outbound = true
	if out, err := run("fixture-value\n", "on", "--hostname", "test-rex", "--auth-key-file", "-", "--allow-tailnet-members", "--outbound", "--json"); err != nil || !strings.Contains(out, `"starting"`) || strings.Contains(out, request.AuthKey) {
		t.Fatalf("enable: output did not contain expected status or exposed its input; error: %v", err)
	}
	if out, err := run("", "off", "--json"); err != nil || out != "{\n  \"state\": \"disabled\"\n}\n" {
		t.Fatalf("disable JSON: got %q, error: %v", out, err)
	}
	if _, err := run("", "on", "--control-url", "file:///tmp/server"); ExitStatus(err) != 2 {
		t.Fatalf("invalid control URL: %v", err)
	}
	if out, err := run("", "off"); err != nil || out != "tailscale: disabled\n" {
		t.Fatalf("disable: got %q, error: %v", out, err)
	}
	if out, err := run("", "pair", "--json"); err != nil || out != "{\n  \"url\": \"https://demo.tail.test\"\n}\n" {
		t.Fatalf("pair: got %q, error: %v", out, err)
	}
	if out, err := run("", "pair"); err != nil || !strings.Contains(out, "▀") || !strings.Contains(out, "https://demo.tail.test") {
		t.Fatalf("pair: expected address and QR code; error: %v", err)
	}
	if out, err := run("", "pair", "--color", "always"); err != nil ||
		!strings.Contains(out, "\x1b[38;5;231m█\x1b[38;5;16;48;5;231m") {
		t.Fatalf("pair: expected the color QR quiet-zone styling; error: %v", err)
	}
}

func TestPairLinkWithoutAddressUsage(t *testing.T) {
	var stderr bytes.Buffer
	app := App{IO: IO{Stderr: &stderr}}
	err := app.Run(t.Context(), "spot", []string{"--color", "never", "pair", "rex://pair"})
	if ExitStatus(err) != 2 || !strings.Contains(stderr.String(), "Error: not a valid Spot pairing link: it has no server address. Copy the whole link again from the server\n\nUsage:") {
		t.Fatalf("missing address: %q (%v)", stderr.String(), err)
	}
}

func TestMalformedPairingLinkUsage(t *testing.T) {
	for link, reason := range map[string]string{
		"rex://bad":            "it doesn't start with rex://pair",
		"rex://pair?a=garbage": "its server address is damaged",
	} {
		var stderr bytes.Buffer
		app := App{IO: IO{Stderr: &stderr}}
		err := app.Run(t.Context(), "spot", []string{"--color", "never", "pair", link})
		want := "Error: not a valid Spot pairing link: " + reason + ". Copy the whole link again from the server\n\nUsage:\n  spot pair [LINK] [flags]\n\nRun \"spot pair --help\" for more information.\n"
		if ExitStatus(err) != 2 || stderr.String() != want {
			t.Fatalf("%s: %q (%v)", link, stderr.String(), err)
		}
	}
}

func TestPairOverSSH(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("PATH", dir)
	t.Setenv("SPOT_SERVER", "")
	ssh := `#!/bin/sh
printf '<%s>\n' "$@"
IFS= read -r invite || :
printf 'input:%s\n' "$invite"
`
	if err := os.WriteFile(filepath.Join(dir, "ssh"), []byte(ssh), 0700); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		args []string
		want string
		hint bool
	}{
		{[]string{"--json"}, "'pair' '--json'>\ninput:\n", false},
		{[]string{"confirm", "123", "456", "--json"}, "'pair' 'confirm' '--json' '--' '123' '456'>\ninput:\n", false},
		{[]string{"rex://pair?example", "--name", "a'b"}, "'pair' '--link-stdin' '--name=a'\"'\"'b'>\ninput:rex://pair?example\n", false},
		{[]string{"--no-wait"}, "'pair' '--no-wait'>\ninput:\n", true},
		{[]string{"list"}, "'pair' 'list'>\ninput:\n", true},
	} {
		var stdout bytes.Buffer
		app := App{IO: IO{Stdin: strings.NewReader(""), Stdout: &stdout}}
		err := app.Run(t.Context(), "spot", append([]string{"-S", "ssh://user@host:2222", "pair"}, tc.args...))
		if got := stdout.String(); err != nil || !strings.HasPrefix(got, "<-T>\n<-o>\n<Port=2222>\n<-->\n<user@host>\n") || !strings.HasSuffix(got, tc.want) {
			t.Fatalf("args %v: %v; output %q", tc.args, err, got)
		}
		if got := strings.Contains(stdout.String(), "SPOT_PAIR_SSH_SERVER='ssh://user@host:2222' 'spot'"); got != tc.hint {
			t.Fatalf("args %v: SSH endpoint hint present: %v", tc.args, got)
		}
	}
}

func TestPairConnectionTimeout(t *testing.T) {
	path := filepath.Join(t.TempDir(), "server.sock")
	listener, err := net.Listen("unix", path)
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	endpoint := "unix://" + path
	var stderr bytes.Buffer
	app := App{IO: IO{Stderr: &stderr}}
	err = app.Run(t.Context(), "spot", []string{"-S", endpoint, "--timeout=100ms", "--color=never", "pair", "list"})
	want := "Error: connecting to Spot server " + endpoint + " timed out after 100ms; increase --timeout: context deadline exceeded\n"
	if ExitStatus(err) != 4 || stderr.String() != want {
		t.Fatalf("timeout: %q (exit %d)", stderr.String(), ExitStatus(err))
	}
}

func TestPairRelaysUnreachable(t *testing.T) {
	var out bytes.Buffer
	err := pairingJoinError(&out, &devicepair.UnansweredPairingError{Label: "lab-expired-check", Err: errors.New("could not connect through the pairing relays")})
	want := "the server did not answer. The pairing link may have expired or been used already, or the server may be off or unable to reach the network. Ask for a new pairing link on the server and try again"
	if ExitStatus(err) != 4 || err.Error() != want || out.String() != "Asking lab-expired-check to pair with this device.\n" {
		t.Fatalf("unreachable relays: stdout %q, %v (exit %d)", &out, err, ExitStatus(err))
	}
}

func TestHomeSetShowUnset(t *testing.T) {
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	srv := httptest.NewServer(control.Control{
		Authorize: func(*http.Request) bool { return true },
		Methods: map[string]control.Method{
			"server.status": func(context.Context, json.RawMessage) (any, error) {
				return json.RawMessage(`{"host_id":"fixture","config":{"generation":3}}`), nil
			},
			"server.whoami": func(context.Context, json.RawMessage) (any, error) {
				return json.RawMessage(`{"principal":{"kind":"local"}}`), nil
			},
		},
	})
	defer srv.Close()
	run := func(args ...string) string {
		t.Helper()
		var out bytes.Buffer
		app := App{IO: IO{Stdout: &out}}
		if err := app.Run(context.Background(), "spot", append([]string{"home"}, args...)); err != nil {
			t.Fatal(err)
		}
		return out.String()
	}
	run("set", srv.URL, "--label", "fixture-home")
	var result homeJSONOutput
	if err := json.Unmarshal([]byte(run("--json")), &result); err != nil || result.Home.Endpoint != srv.URL || result.Home.HostID != "fixture" || result.Home.Label != "fixture-home" || !strings.Contains(string(result.Config), "generation") {
		t.Fatalf("home: %+v, error: %v", result.Home, err)
	}
	run("unset")
	if got := run("--json"); !strings.Contains(got, `"this_machine":true`) {
		t.Fatal(got)
	}
}

func TestHostsUseConfiguredHome(t *testing.T) {
	store, handler, err := control.NewSessionControl(func(*http.Request) bool { return true })
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	store.SetLocalStatus(localendpoint.Endpoint{Network: "unix", Address: "/fixture"}, "fixture-home")
	srv := httptest.NewServer(handler)
	defer srv.Close()
	first, second := t.TempDir(), t.TempDir()
	run := func(dir string, args ...string) (string, error) {
		t.Helper()
		t.Setenv("XDG_STATE_HOME", dir)
		var out bytes.Buffer
		app := App{IO: IO{Stdout: &out}}
		err := app.Run(t.Context(), "spot", args)
		return out.String(), err
	}
	must := func(dir string, args ...string) string {
		t.Helper()
		out, err := run(dir, args...)
		if err != nil {
			t.Fatal(err)
		}
		return out
	}
	for _, dir := range []string{first, second} {
		must(dir, "home", "set", srv.URL)
	}
	must(first, "hosts", "add", "Lab", "https://lab.example")
	if got := must(second, "hosts", "--json"); !strings.Contains(got, "https://lab.example") {
		t.Fatal(got)
	}
	must(second, "hosts", "edit", "Lab", "--label", "Studio")
	if got := must(first, "hosts", "--json"); !strings.Contains(got, "Studio") {
		t.Fatal(got)
	}
	must(first, "hosts", "remove", "Studio")
	var listed hostsListOutput
	if got := must(second, "hosts", "--json"); json.Unmarshal([]byte(got), &listed) != nil || listed.Hosts == nil || len(listed.Hosts) != 0 {
		t.Fatal(got)
	}
	store.SetLocalStatus(localendpoint.Endpoint{Network: "unix", Address: "/fixture"}, "persisted-home", "fixture-home")
	must(first, "hosts", "add", "Migrated", "https://migrated.example")
	must(second, "hosts", "remove", "Migrated")
	store.SetLocalStatus(localendpoint.Endpoint{Network: "unix", Address: "/fixture"}, "replaced-home")
	if _, err := run(first, "hosts", "add", "Wrong", "http://other.example"); err == nil || !strings.Contains(err.Error(), "home host ID changed") {
		t.Fatalf("expected home identity error, got %v", err)
	}
	listed = hostsListOutput{}
	if got := must(first, "-S", srv.URL, "hosts", "--json"); json.Unmarshal([]byte(got), &listed) != nil || listed.Hosts == nil || len(listed.Hosts) != 0 {
		t.Fatalf("unexpected mutation: %s", got)
	}
}

func TestPairedHostsReplayWhenHomeReturns(t *testing.T) {
	state := t.TempDir()
	t.Setenv("XDG_STATE_HOME", state)
	store, handler, err := control.NewSessionControl(func(*http.Request) bool { return true })
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	store.SetLocalStatus(localendpoint.Endpoint{Network: "unix", Address: "/fixture"}, "fixture-home")
	var offline atomic.Bool
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if offline.Load() {
			http.Error(w, "offline", http.StatusServiceUnavailable)
			return
		}
		handler.ServeHTTP(w, r)
	}))
	defer srv.Close()
	var out bytes.Buffer
	app := App{IO: IO{Stdout: &out}}
	if err := app.Run(t.Context(), "spot", []string{"home", "set", srv.URL}); err != nil {
		t.Fatal(err)
	}
	cmd := &cobra.Command{}
	cmd.SetContext(t.Context())
	cmd.SetErr(&out)
	target := endpoint{timeout: time.Second}
	root := filepath.Join(state, "spot")
	host := hostRecord{}
	id := "0102030405060708090a0b0c0d0e0f10"
	host.set("id", id)
	host.set("label", "Workshop")
	host.set("endpoints", []string{"pair://" + id, "https://workshop.example"})
	host.set("added_from", "desk")
	offline.Store(true)
	out.Reset()
	if err := target.syncPairedHost(cmd, root, host, false); err != nil {
		t.Fatal(err)
	}
	if got := out.String(); got != "home is not reachable, so this machine holds the change. It will be sent to home the next time spot hosts can reach it.\n" {
		t.Fatalf("offline notice: %q", got)
	}
	offline.Store(false)
	out.Reset()
	if err := app.Run(t.Context(), "spot", []string{"hosts", "--json"}); err != nil {
		t.Fatal(err)
	}
	var listed hostsListOutput
	var endpoints bytes.Buffer
	if err := json.Compact(&endpoints, host["endpoints"]); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(out.Bytes(), &listed); err != nil || len(listed.Hosts) != 1 ||
		listed.Hosts[0].Host.field("label") != "Workshop" || listed.Hosts[0].Host.field("added_from") != "desk" {
		t.Fatalf("unexpected replayed host: %s (%v)", out.String(), err)
	}
	var gotEndpoints bytes.Buffer
	if err := json.Compact(&gotEndpoints, listed.Hosts[0].Host["endpoints"]); err != nil || gotEndpoints.String() != endpoints.String() {
		t.Fatalf("unexpected replayed endpoints: %s (%v)", gotEndpoints.String(), err)
	}
	home, err := target.homeConnectConfig()
	if err != nil {
		t.Fatal(err)
	}
	if pending, err := os.ReadDir(pairedHostChangesDir(root, home)); err != nil || len(pending) != 0 {
		t.Fatalf("successful change was not cleared: %v, %v", pending, err)
	}
}

func TestHeldHomeHostsFileFormat(t *testing.T) {
	const want = "{\n  \"version\": 1,\n  \"entries\": [\n" +
		"    {\"id\":\"host:1\",\"label\":\"offline\",\"endpoints\":[\"unix:///offline.sock\"],\"added_from\":\"client\"},\n" +
		"    {\"added_from\":\"client\",\"endpoints\":[\"unix:///edit.sock\"],\"id\":\"host:2\",\"label\":\"edited\",\"updated_at\":\"2026-12-21T05:09:06Z\"}\n" +
		"  ],\n  \"removals\": [\n    {\"id\":\"host:3\"}\n  ]\n}\n"
	var waiting homeHostsFile
	if err := json.Unmarshal([]byte(want), &waiting); err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	if err := writeHomeHostsFile(dir, homeHostsWaitingFile, waiting); err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(filepath.Join(dir, homeHostsWaitingFile))
	if err != nil || string(got) != want {
		t.Fatalf("waiting file: %q (%v)", got, err)
	}
}

func TestOrdinaryHostsReplayWhenHomeReturns(t *testing.T) {
	state := t.TempDir()
	t.Setenv("XDG_STATE_HOME", state)
	store, handler, err := control.NewSessionControl(func(*http.Request) bool { return true })
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	store.SetLocalStatus(localendpoint.Endpoint{Network: "unix", Address: "/fixture"}, "fixture-home")
	var offline atomic.Bool
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if offline.Load() {
			http.Error(w, "offline", http.StatusServiceUnavailable)
			return
		}
		handler.ServeHTTP(w, r)
	}))
	defer srv.Close()
	var stdout, stderr bytes.Buffer
	app := App{IO: IO{Stdout: &stdout, Stderr: &stderr}}
	run := func(args ...string) string {
		t.Helper()
		stdout.Reset()
		if err := app.Run(t.Context(), "spot", args); err != nil {
			t.Fatal(err)
		}
		return stdout.String()
	}
	run("home", "set", srv.URL, "--label", "home")
	run("hosts", "add", "edit", "https://edit.example")
	run("hosts", "add", "remove", "https://remove.example")
	run("hosts", "--json")
	offline.Store(true)
	if got := run("hosts", "add", "added", "https://added.example"); got != "home is not reachable. Holding \"added\" on this machine. It will be sent to home the next time spot hosts can reach it.\n" {
		t.Fatalf("offline notice: %q", got)
	}
	run("hosts", "edit", "edit", "--label", "changed")
	run("hosts", "remove", "remove")
	list := func(args ...string) {
		t.Helper()
		var listed hostsListOutput
		raw := run(args...)
		if err := json.Unmarshal([]byte(raw), &listed); err != nil || len(listed.Hosts) != 2 {
			t.Fatalf("hosts: %s (%v)", raw, err)
		}
		labels := map[string]bool{listed.Hosts[0].Host.field("label"): true, listed.Hosts[1].Host.field("label"): true}
		if !labels["added"] || !labels["changed"] {
			t.Fatalf("hosts: %s", raw)
		}
	}
	list("hosts", "--json")
	dir := filepath.Join(state, "spot", "homes", "fixture-home", "hosts")
	for _, path := range []string{filepath.Join(dir, homeHostsWaitingFile), filepath.Join(dir, "..", ".lock")} {
		info, err := os.Stat(path)
		if err != nil || info.Mode().Perm() != 0600 {
			t.Fatalf("private queue file %s: %v (%v)", path, info, err)
		}
	}
	waiting, err := readHomeHostsFile(dir, homeHostsWaitingFile)
	if err != nil || len(waiting.Entries) != 2 || len(waiting.Removals) != 1 {
		t.Fatalf("waiting: %+v (%v)", waiting, err)
	}
	offline.Store(false)
	stderr.Reset()
	list("hosts", "--json")
	if got := stderr.String(); got != "Sent 3 held changes to home.\n" {
		t.Fatalf("replay notice: %q", got)
	}
	list("-S", srv.URL, "hosts", "--json")
	if _, err := os.Stat(filepath.Join(dir, homeHostsWaitingFile)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("waiting file was not cleared: %v", err)
	}
}

func TestServerStartExistingFixture(t *testing.T) {
	dir, err := os.MkdirTemp("", "spot-start-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	socket := filepath.Join(dir, "spot.sock")
	wait := make(chan error, 1)
	go func() {
		app := App{IO: IO{Stderr: io.Discard}}
		wait <- app.Run(ctx, "spot", []string{"server", "run", "--restore=false", "--listen", "unix://" + socket})
	}()
	defer func() {
		cancel()
		if err := <-wait; err != nil {
			t.Error(err)
		}
	}()
	for {
		if _, err := control.CallUnix(ctx, socket, "server.status", nil); err == nil {
			break
		}
		select {
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		case <-time.After(10 * time.Millisecond):
		}
	}
	var out, diagnostic bytes.Buffer
	app := App{IO: IO{Stdout: &out, Stderr: &diagnostic}}
	if err := app.Run(ctx, "spot", []string{"-S", "unix://" + socket, "server", "start", "--state-dir", dir, "--env", "SPOT_TEST_VALUE=fixture-value", "--json"}); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), `"started":false`) || !strings.Contains(diagnostic.String(), "--env SPOT_TEST_VALUE did not apply") || strings.Contains(diagnostic.String(), "fixture-value") {
		t.Fatalf("start did not report an unchanged server and unapplied environment")
	}
}

func TestMacOSDefaultServerEndpoint(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("macOS default server")
	}
	home, err := os.MkdirTemp("/tmp", "spot-mac-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(home) })
	t.Setenv("HOME", home)
	t.Setenv("SPOT_SERVER", "")
	t.Setenv("XDG_STATE_HOME", "")
	var out bytes.Buffer
	app := App{IO: IO{Stdout: &out, Stderr: io.Discard}}
	err = app.Run(context.Background(), "spot", []string{"server", "status", "--json"})
	if err == nil || !strings.Contains(err.Error(), "Error: spot server is not running") ||
		!strings.Contains(err.Error(), "/Library/Application%20Support/spot/server.sock") {
		t.Fatalf("default macOS status error: %v", err)
	}
	socket := filepath.Join(home, "Library", "Application Support", "spot", "server.sock")
	address := "unix://" + strings.ReplaceAll(socket, " ", "%20")
	endpoint, err := resolveLocalEndpoint(address)
	if err != nil || endpoint.Address != socket || endpoint.String() != address {
		t.Fatalf("endpoint %v: %v", endpoint, err)
	}
	state, log, err := macOSServerPaths(endpoint, "")
	wantLog := serverLogPath(filepath.Dir(socket), socket)
	if err != nil || log != wantLog || state != strings.TrimSuffix(wantLog, ".log") {
		t.Fatalf("macOS state %q and log %q: %v", state, log, err)
	}
	if err := os.MkdirAll(socket, 0700); err != nil {
		t.Fatal(err)
	}
	err = app.Run(context.Background(), "spot", []string{"server", "start"})
	if err == nil || err.Error() != "Error: refusing to replace non-socket path "+socket {
		t.Fatalf("blocked macOS start error: %v", err)
	}
	err = app.Run(context.Background(), "spot", []string{"server", "status", "--json"})
	if err == nil || !strings.HasPrefix(err.Error(), "Error: spot server is not running\n") {
		t.Fatalf("blocked macOS status error: %v", err)
	}
	if info, err := os.Lstat(socket); err != nil || !info.IsDir() {
		t.Fatalf("socket conflict was not preserved: %v, %v", info, err)
	}
}

func TestTerminfoRemoveAccountGuard(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
	guard := filepath.Join(home, ".config", "spot", "ssh_config")
	config := filepath.Join(home, ".ssh", "config")
	for path, contents := range map[string]string{
		guard:  "# Written by \"spot terminfo setup\". Spot owns this file\n",
		config: "Include " + guard + "\nHost *\n  ForwardAgent no\n",
	} {
		if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(contents), 0600); err != nil {
			t.Fatal(err)
		}
	}
	run := func(flags ...string) string {
		t.Helper()
		var out bytes.Buffer
		app := App{IO: IO{Stdout: &out}}
		if err := app.Run(context.Background(), "spot", append([]string{"terminfo", "remove", "--json"}, flags...)); err != nil {
			t.Fatal(err)
		}
		return out.String()
	}
	if got := run("--dry-run"); !strings.Contains(got, "would_remove") {
		t.Fatal(got)
	}
	if _, err := os.Stat(guard); err != nil {
		t.Fatal(err)
	}
	if got := run(); !strings.Contains(got, "\"status\":\"removed\"") {
		t.Fatal(got)
	}
	if _, err := os.Stat(guard); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("expected guard to be removed, got %v", err)
	}
	raw, err := os.ReadFile(config)
	if err != nil || string(raw) != "Host *\n  ForwardAgent no\n" {
		t.Fatalf("config = %q, err = %v", raw, err)
	}
}

func TestConfigCheck(t *testing.T) {
	config := filepath.Join(t.TempDir(), "init.lua")
	t.Setenv("SPOT_CONFIG", config)
	run := func(args ...string) (string, error) {
		cmd := NewRoot()
		var output bytes.Buffer
		cmd.SetOut(&output)
		cmd.SetArgs(append([]string{"config", "check"}, args...))
		err := cmd.Execute()
		return output.String(), err
	}
	if text, err := run("--json"); err != nil || !strings.Contains(text, `"exists":false`) {
		t.Fatal(text, err)
	}
	if err := os.WriteFile(config, []byte(`rex.bind("ctrl+g", "pane.zoom")`), 0600); err != nil {
		t.Fatal(err)
	}
	if text, err := run(config); err != nil || !strings.Contains(text, "Bindings: 1") {
		t.Fatal(text, err)
	}
	program := "/usr/bin/true"
	if runtime.GOOS == "windows" {
		program = "C:/Windows/System32/cmd.exe"
	}
	source := strings.ReplaceAll(`rex.plugin({name="dev.test", command={"PROGRAM"}, enabled=false})
rex.plugin({name="dev.invalid", command={"true"}})`, "PROGRAM", program)
	if err := os.WriteFile(config, []byte(source), 0600); err != nil {
		t.Fatal(err)
	}
	report := configCheckReport{}
	if text, err := run("--json"); err != nil || json.Unmarshal([]byte(text), &report) != nil ||
		len(report.Plugins) != 1 || report.Plugins[0] != (configCheckPlugin{"dev.test", program, false, filepath.Base(config) + ":1"}) ||
		len(report.Diagnostics) != 1 || report.Diagnostics[0].Severity != "warning" ||
		!strings.Contains(report.Diagnostics[0].Message, "absolute path") {
		t.Fatal(text, err)
	}
	if err := os.WriteFile(config, []byte("bad syntax"), 0600); err != nil {
		t.Fatal(err)
	}
	if text, err := run("--json"); err == nil || !strings.Contains(text, `"severity":"error"`) {
		t.Fatal(text, err)
	}
}

func TestRemoteServerUninstall(t *testing.T) {
	dir := t.TempDir()
	ssh := filepath.Join(dir, "ssh")
	log := filepath.Join(dir, "ssh.log")
	t.Setenv("PATH", dir)
	t.Setenv("SPOT_TEST_SSH_LOG", log)
	script := `#!/bin/sh
for last; do :; done
case "$last" in
  *'uname -s'*) printf 'os=Linux\nuid=1000\nuser=test\nspot=/bin/spot\n' ;;
  "'/bin/spot' 'server' 'uninstall' '--json'")
    printf '%s\n' "$@" >"$SPOT_TEST_SSH_LOG"
    printf '{"disabled":true}' ;;
  *) exit 23 ;;
esac
`
	if err := os.WriteFile(ssh, []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	run := func(input string, args ...string) (string, error) {
		root := NewRoot()
		var out, diagnostics bytes.Buffer
		root.SetIn(strings.NewReader(input))
		root.SetOut(&out)
		root.SetErr(&diagnostics)
		root.SetArgs(append([]string{"server"}, args...))
		err := root.Execute()
		return out.String(), err
	}
	if _, err := run("", "install", "ssh://test@fixture:2222", "--", "--listen=tcp://localhost:80"); err == nil || !strings.Contains(err.Error(), "server flags after -- cannot be used") {
		t.Fatalf("install argument validation: %v", err)
	}
	if _, err := run("n\n", "uninstall", "ssh://test@fixture:2222"); err == nil || !strings.Contains(err.Error(), "not confirmed") {
		t.Fatalf("declining uninstall: %v", err)
	}
	if _, err := os.Stat(log); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("uninstall ran without confirmation: %v", err)
	}
	if out, err := run("", "uninstall", "--yes", "--json", "ssh://test@fixture:2222"); err != nil || !json.Valid([]byte(out)) || !strings.Contains(out, `"disabled": true`) {
		t.Fatalf("uninstall result: %s, %v", out, err)
	}
	if data, err := os.ReadFile(log); err != nil || !strings.Contains(string(data), "Port=2222\n") || !strings.Contains(string(data), "test@fixture\n") {
		t.Fatalf("SSH arguments: %s, %v", data, err)
	}
}

func TestServerStopOverUnix(t *testing.T) {
	socket := filepath.Join(t.TempDir(), "stop.sock")
	listener, err := net.Listen("unix", socket)
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	requests := make(chan json.RawMessage, 2)
	store, handler, err := control.NewSessionControl(func(*http.Request) bool { return true })
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	stop := handler.Methods["server.stop"]
	handler.Methods["server.stop"] = func(ctx context.Context, payload json.RawMessage) (any, error) {
		requests <- payload
		return stop(ctx, payload)
	}
	server := &http.Server{Handler: handler}
	defer server.Close()
	go server.Serve(listener)
	tcp := httptest.NewServer(handler)
	defer tcp.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	for _, method := range []string{"server.stop", "server.apple.privacy_status", "server.apple.grant_file_access"} {
		if _, err := control.Call(ctx, tcp.URL+"/api/control", method, nil); err == nil || !strings.Contains(err.Error(), "forbidden") {
			t.Fatal(method, err)
		}
	}
	if raw, err := control.CallUnix(ctx, socket, "server.apple.privacy_status", nil); err != nil || string(raw) != `{"services":[]}` {
		t.Fatal(string(raw), err)
	}
	const grant = "server.apple.grant_file_access"
	payload, err := json.Marshal(map[string]any{"files": []map[string]string{
		{"path": filepath.Dir(socket)}, {"path": "relative", "token": "unused"}, {"path": socket},
	}})
	if err != nil {
		t.Fatal(err)
	}
	if raw, err := control.CallUnix(ctx, socket, grant, payload); err != nil || strings.Count(string(raw), `"access":"readable"`) != 1 || strings.Count(string(raw), `"access":"denied"`) != 2 {
		t.Fatal(string(raw), err)
	}
	if _, err := control.CallUnix(ctx, socket, grant, json.RawMessage(`{"files":[{"path":"foo","extra":true}]}`)); err == nil || !strings.Contains(err.Error(), "bad_request") {
		t.Fatal(err)
	}
	api := NewRoot()
	var output bytes.Buffer
	api.SetOut(&output)
	api.SetArgs([]string{"-S", "unix://" + socket, "api", "call", "server.apple.privacy_status"})
	if err := api.ExecuteContext(ctx); err != nil || strings.TrimSpace(output.String()) != `{"services":[]}` {
		t.Fatal(output.String(), err)
	}
	if _, err := control.CallUnix(ctx, socket, "server.stop", json.RawMessage(`{"extra":true}`)); err == nil || !strings.Contains(err.Error(), "bad_request") {
		t.Fatal(err)
	}
	<-requests

	cmd := NewRoot()
	cmd.SetArgs([]string{"-S", "unix://" + socket, "server", "stop", "--if-idle"})
	if err := cmd.ExecuteContext(ctx); err == nil || !strings.Contains(err.Error(), "not_supported") {
		t.Fatal(err)
	}
	select {
	case raw := <-requests:
		if string(raw) != `{"if_idle":true}` {
			t.Fatal(string(raw))
		}
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
}

func TestForegroundServerStop(t *testing.T) {
	dir, err := os.MkdirTemp("", "spot-run-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	socket := filepath.Join(dir, "ws.sock")
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	run := func(args ...string) error {
		cmd := NewRoot()
		cmd.SetArgs(args)
		return cmd.ExecuteContext(ctx)
	}
	done := make(chan error, 1)
	go func() { done <- run("server", "run", "--restore=false", "--listen", "unix://"+socket) }()
	for {
		if _, err := control.CallUnix(ctx, socket, "server.status", nil); err == nil {
			break
		}
		select {
		case err := <-done:
			t.Fatal("server exited before startup:", err)
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		case <-time.After(10 * time.Millisecond):
		}
	}
	legacy, err := control.OpenUnixControl(ctx, socket, control.Revision)
	if err != nil {
		t.Fatal(err)
	}
	defer legacy.Close()
	raw, err := legacy.Call(ctx, "server.version", nil)
	if err != nil {
		t.Fatal(err)
	}
	var version versionInfo
	if err := json.Unmarshal(raw, &version); err != nil || version.Revision != control.PreviewRevision {
		t.Fatalf("legacy client server.version: %s: %v", raw, err)
	}
	if _, err := control.CallUnix(ctx, socket, "session.create", nil); err != nil {
		t.Fatal(err)
	}
	if err := run("-S", "unix://"+socket, "server", "stop", "--if-idle"); err == nil || !strings.Contains(err.Error(), "conflict") {
		t.Fatal(err)
	} else if ExitStatus(err) != 1 || !strings.HasSuffix(err.Error(), ", so it was not stopped") {
		t.Fatalf("idle stop refusal: %v (status %d)", err, ExitStatus(err))
	}
	if err := run("-S", "unix://"+socket, "server", "stop"); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	if _, err := os.Lstat(socket); !os.IsNotExist(err) {
		t.Fatal("socket was not removed:", err)
	}
}

func TestForegroundExtraListenerAndExitEmpty(t *testing.T) {
	dir, err := os.MkdirTemp("", "spot-extra-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	primary, extra := filepath.Join(dir, "primary.sock"), filepath.Join(dir, "extra.sock")
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	cmd := NewRoot()
	cmd.SetArgs([]string{"server", "run", "--listen", "unix://" + primary, "--extra-listen", "unix://" + extra, "--restore=false", "--exit-empty"})
	done := make(chan error, 1)
	go func() { done <- cmd.ExecuteContext(ctx) }()
	for {
		if _, err := control.CallUnix(ctx, extra, "server.status", nil); err == nil {
			break
		}
		select {
		case err := <-done:
			t.Fatalf("server stopped before its first session: %v", err)
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		case <-time.After(10 * time.Millisecond):
		}
	}
	raw, err := control.CallUnix(ctx, primary, "session.create", nil)
	if err != nil {
		t.Fatal(err)
	}
	var created struct {
		ID string `json:"session_id"`
	}
	if err := json.Unmarshal(raw, &created); err != nil || created.ID == "" {
		t.Fatalf("session.create: %s: %v", raw, err)
	}
	payload, err := json.Marshal(map[string]string{"session_id": created.ID})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := control.CallUnix(ctx, extra, "session.destroy", payload); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	for _, socket := range []string{primary, extra} {
		if _, err := os.Lstat(socket); !os.IsNotExist(err) {
			t.Fatalf("%s was not removed: %v", socket, err)
		}
	}
}

func TestForegroundServerLogging(t *testing.T) {
	dir := t.TempDir()
	if err := os.Chmod(dir, 0700); err != nil {
		t.Fatal(err)
	}
	socket := filepath.Join(dir, "spot.sock")
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	cmd := NewRoot()
	var logs bytes.Buffer
	cmd.SetErr(&logs)
	cmd.SetArgs([]string{"server", "run", "--restore=false", "--listen", "unix://" + socket, "--log-format=json", "--log-level=INFO", "--socket-mode=0660"})
	done := make(chan error, 1)
	go func() { done <- cmd.ExecuteContext(ctx) }()
	for {
		if _, err := control.CallUnix(ctx, socket, "server.status", nil); err == nil {
			break
		}
		select {
		case err := <-done:
			t.Fatal("server exited before startup:", err)
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		case <-time.After(10 * time.Millisecond):
		}
	}
	info, err := os.Stat(socket)
	if err != nil {
		t.Fatal(err)
	}
	if mode := info.Mode().Perm(); mode != 0660 {
		t.Fatalf("socket mode: got %04o, want 0660", mode)
	}
	cancel()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	type record struct {
		Level  string `json:"level"`
		Socket string `json:"socket"`
		Method string `json:"netapi_method"`
		Msg    string `json:"msg"`
	}
	var line record
	records := json.NewDecoder(bytes.NewReader(logs.Bytes()))
	if err := records.Decode(&line); err != nil || line.Level != "INFO" || line.Socket != socket {
		t.Fatalf("server log: %q (%v)", logs.String(), err)
	}
	line = record{}
	if err := records.Decode(&line); err != nil || line.Level != "INFO" || line.Msg != "control opened" {
		t.Fatalf("connection log: %q (%v)", logs.String(), err)
	}
	line = record{}
	if err := records.Decode(&line); err != nil || line.Level != "INFO" || line.Method != "server.status" {
		t.Fatalf("request log: %q (%v)", logs.String(), err)
	}
}

func TestForegroundServerRestoresState(t *testing.T) {
	dir, err := os.MkdirTemp("", "spot-save-")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(dir)
	socket := filepath.Join(dir, "ws.sock")
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	start := func(socket string, extra ...string) <-chan error {
		cmd := NewRoot()
		cmd.SetArgs(append([]string{"server", "run", "--listen", "unix://" + socket}, extra...))
		done := make(chan error, 1)
		go func() { done <- cmd.ExecuteContext(ctx) }()
		return done
	}
	list := func(done <-chan error) string {
		t.Helper()
		for {
			raw, err := control.CallUnix(ctx, socket, "session.list", nil)
			if err == nil {
				return string(raw)
			}
			select {
			case err := <-done:
				t.Fatal("server exited before startup:", err)
			case <-ctx.Done():
				t.Fatal(ctx.Err())
			case <-time.After(10 * time.Millisecond):
			}
		}
	}
	stop := func(done <-chan error) {
		t.Helper()
		if _, err := control.CallUnix(ctx, socket, "server.stop", nil); err != nil {
			t.Fatal(err)
		}
		select {
		case err := <-done:
			if err != nil {
				t.Fatal(err)
			}
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		}
	}
	done := start(socket, "--state-dir", dir)
	list(done)
	select {
	case err := <-start(filepath.Join(dir, "other.sock"), "--state-dir", dir):
		if err == nil || !strings.Contains(err.Error(), "lock fixture state") {
			t.Fatal(err)
		}
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	if _, err := control.CallUnix(ctx, socket, "session.create", json.RawMessage(`{"label":"saved"}`)); err != nil {
		t.Fatal(err)
	}
	want := list(done)
	if !strings.Contains(want, "saved") {
		t.Fatal(want)
	}
	stop(done)
	done = start(socket, "--restore=false", "--state-dir", dir)
	if got := list(done); strings.Contains(got, "saved") {
		t.Fatal(got)
	}
	stop(done)
	done = start(socket, "--state-dir", dir)
	if got := list(done); got != want {
		t.Fatalf("restored %s, want %s", got, want)
	}
	discard := func(extra ...string) (string, error) {
		cmd := NewRoot()
		var out bytes.Buffer
		cmd.SetOut(&out)
		cmd.SetArgs(append([]string{"-S", "unix://" + socket, "server", "stop", "--discard", "--state-dir", dir}, extra...))
		err := cmd.ExecuteContext(ctx)
		return out.String(), err
	}
	if _, err := discard("--if-idle"); err == nil || !strings.Contains(err.Error(), "server has sessions") {
		t.Fatalf("idle stop and discard: %v", err)
	}
	if got := list(done); got != want {
		t.Fatalf("idle stop changed sessions: %s", got)
	}
	if out, err := discard(); err != nil || !strings.Contains(out, "Deleted its saved sessions.") {
		t.Fatalf("stop and discard: %s, %v", out, err)
	}
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	if out, err := discard(); err != nil || !strings.Contains(out, "No Spot server was running, and there were no saved sessions") {
		t.Fatalf("discard while stopped: %s, %v", out, err)
	}
	done = start(socket, "--state-dir", dir)
	if got := list(done); strings.Contains(got, "saved") {
		t.Fatalf("discarded sessions restored: %s", got)
	}
	stop(done)
}

func TestConfigReloadOverUnixFixture(t *testing.T) {
	dir, err := os.MkdirTemp("", "spot-config-")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(dir)
	socket := filepath.Join(dir, "ws.sock")
	listener, err := net.Listen("unix", socket)
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	config := filepath.Join(dir, "init.lua")
	t.Setenv("SPOT_CONFIG", config)
	store, h, err := control.NewSessionControl(func(*http.Request) bool { return true })
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	server := &http.Server{Handler: h}
	defer server.Close()
	go server.Serve(listener)
	tcp := httptest.NewServer(h)
	defer tcp.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	client, err := control.OpenControl(ctx, tcp.URL+"/api/control", nil)
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	if _, err := client.Call(ctx, "server.config_reload", nil); err == nil || !strings.Contains(err.Error(), "forbidden") {
		t.Fatal(err)
	}
	write := func(source string) {
		t.Helper()
		if err := os.WriteFile(config, []byte(source), 0600); err != nil {
			t.Fatal(err)
		}
	}
	run := func() (string, error) {
		cmd := NewRoot()
		var output bytes.Buffer
		cmd.SetOut(&output)
		cmd.SetArgs([]string{"-S", "unix://" + socket, "config", "reload", "--json"})
		err := cmd.ExecuteContext(ctx)
		return output.String(), err
	}
	keymap := func() string {
		t.Helper()
		raw, err := client.Call(ctx, "client.keymap", json.RawMessage(`{"server_actions":"none"}`))
		if err != nil {
			t.Fatal(err)
		}
		return string(raw)
	}
	write(`rex.bind("ctrl+g", function() return true end)`)
	if output, err := run(); err != nil || !strings.Contains(output, `"generation":1`) {
		t.Fatal(output, err)
	}
	if raw, err := client.Call(ctx, "server.status", nil); err != nil || !strings.Contains(string(raw), `"config":{"generation":1,"hash":"`) || strings.Contains(string(raw), `"hash":""`) {
		t.Fatal(string(raw), err)
	}
	ev, err := client.ReadEvent(ctx)
	if err != nil || ev.Method != "keymap_changed" || !strings.Contains(string(ev.Payload), `"generation":1`) {
		t.Fatal(ev, err)
	}
	if got := keymap(); !strings.Contains(got, `"keys":["ctrl+g"]`) {
		t.Fatal(got)
	}
	write("bad syntax")
	if output, err := run(); err == nil || !strings.Contains(output, `"generation":2`) {
		t.Fatal(output, err)
	}
	if got := keymap(); !strings.Contains(got, `"keys":["ctrl+g"]`) {
		t.Fatal(got)
	}
	if err := os.Remove(config); err != nil {
		t.Fatal(err)
	}
	if output, err := run(); err != nil || !strings.Contains(output, `"generation":3`) {
		t.Fatal(output, err)
	}
	if got := keymap(); strings.Contains(got, "ctrl+g") {
		t.Fatal(got)
	}
	write(`rex.bind("ctrl+shift+q", "pane.split")`)
	if output, err := run(); err != nil || !strings.Contains(output, `"generation":4`) {
		t.Fatal(output, err)
	}
	if got := keymap(); !strings.Contains(got, `"keys":["ctrl+shift+q"],"action":"pane.split"`) {
		t.Fatal(got)
	}
}

func TestEventsOverFixture(t *testing.T) {
	store, h, err := control.NewSessionControl(func(*http.Request) bool { return true })
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	srv := httptest.NewServer(h)
	defer srv.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	ready := make(chan struct{})
	out := &eventStopWriter{ready: ready, cancel: cancel}
	root := NewRoot()
	root.SetOut(out)
	root.SetArgs([]string{"-S", srv.URL, "events", "--all", "--json"})
	exit := make(chan error, 1)
	go func() { exit <- root.ExecuteContext(ctx) }()
	producer, err := control.OpenControl(ctx, srv.URL+"/api/control", nil)
	if err != nil {
		t.Fatal(err)
	}
	defer producer.Close()
	ticker := time.NewTicker(10 * time.Millisecond)
	defer ticker.Stop()
	for {
		select {
		case <-ready:
			<-exit
			if !strings.Contains(out.String(), `"type":"session_created"`) {
				t.Fatal(out.String())
			}
			return
		case err := <-exit:
			if strings.Contains(out.String(), `"type":"session_created"`) {
				return
			}
			t.Fatal(err)
		case <-ticker.C:
			if _, err := producer.Call(ctx, "session.create", nil); err != nil && ctx.Err() == nil {
				t.Fatal(err)
			}
		}
	}
}

func TestRenderKeymapArgs(t *testing.T) {
	var view keymapResult
	if err := json.Unmarshal([]byte(`{"bindings":[
		{"keys":["a"],"action":"example","args":{"value": 1}},
		{"keys":["b"],"action":"default"}
	]}`), &view); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	cmd := NewRoot()
	cmd.SetOut(&out)
	if err := renderKeymap(cmd, view); err != nil {
		t.Fatal(err)
	}
	if got := out.String(); !strings.Contains(got, `{"value":1}`) || !strings.Contains(got, "default  -") {
		t.Fatal(got)
	}
}

func TestRenderSessionEvent(t *testing.T) {
	var out bytes.Buffer
	event := streamEvent{Type: "session_event", Payload: json.RawMessage(`{
		"session_id":"session:0123456789ab",
		"event":{"type":"window_closed","payload":{"window_id":"window:abcdef012345"}}
	}`)}
	if err := newHumanEventRenderer(&out)(event); err != nil {
		t.Fatal(err)
	}
	for _, part := range []string{"window_closed", "session …6789ab", "window …012345"} {
		if !strings.Contains(out.String(), part) {
			t.Fatalf("missing %q in %q", part, out.String())
		}
	}
}

func TestWaitOverFixture(t *testing.T) {
	store, h, err := control.NewSessionControl(func(*http.Request) bool { return true })
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	resolved := make(chan struct{})
	resolve := h.Methods["target.resolve"]
	h.Methods["target.resolve"] = func(ctx context.Context, raw json.RawMessage) (any, error) {
		out, err := resolve(ctx, raw)
		resolved <- struct{}{}
		return out, err
	}
	srv := httptest.NewServer(h)
	defer srv.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	url := srv.URL + "/api/control"
	raw, err := control.CallWithPayload(ctx, url, "session.create", json.RawMessage(`{"label":"work"}`), nil)
	if err != nil {
		t.Fatal(err)
	}
	var created struct {
		ID string `json:"session_id"`
	}
	if err = json.Unmarshal(raw, &created); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	root := NewRoot()
	root.SetOut(&out)
	root.SetArgs([]string{"-S", srv.URL, "wait", created.ID, "--json"})
	exit := make(chan error, 1)
	go func() { exit <- root.ExecuteContext(ctx) }()
	select {
	case <-resolved:
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	if _, err := control.CallWithPayload(ctx, url, "session.destroy", json.RawMessage(`{"session_id":"`+created.ID+`"}`), nil); err != nil {
		t.Fatal(err)
	}
	if err := <-exit; err != nil || !strings.Contains(out.String(), created.ID) {
		t.Fatal(out.String(), err)
	}
	root = NewRoot()
	root.SetArgs([]string{"-S", srv.URL, "wait", created.ID, "--for", "1ns"})
	err = root.ExecuteContext(ctx)
	if !errors.Is(err, context.DeadlineExceeded) || !strings.Contains(err.Error(), "wait timed out after 1ns") {
		t.Fatal(err)
	}
}

func TestWaitTargetNotFound(t *testing.T) {
	store, h, err := control.NewSessionControl(func(*http.Request) bool { return true })
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	srv := httptest.NewServer(h)
	defer srv.Close()
	root := NewRoot()
	root.SetArgs([]string{"-S", srv.URL, "wait", "missing"})
	err = root.Execute()
	var resolution *targetError
	if !errors.As(err, &resolution) || ExitStatus(err) != 3 || resolution.result.Query != "missing" {
		t.Fatalf("unexpected resolution error: %v", err)
	}
}

func TestWaitTimeoutOverUnix(t *testing.T) {
	dir, err := os.MkdirTemp("", "spot-wait-")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(dir)
	socket := filepath.Join(dir, "server.sock")
	listener, err := net.Listen("unix", socket)
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	store, h, err := control.NewSessionControl(func(*http.Request) bool { return true })
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	server := &http.Server{Handler: h}
	defer server.Close()
	go server.Serve(listener)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if _, err := control.CallUnix(ctx, socket, "session.create", json.RawMessage(`{"label":"work"}`)); err != nil {
		t.Fatal(err)
	}
	var out, diagnostics bytes.Buffer
	app := App{IO: IO{Stdout: &out, Stderr: &diagnostics}}
	err = app.Run(ctx, "spot", []string{"-S", "unix://" + socket, "wait", "work", "--for", "80ms"})
	if ExitStatus(err) != 1 || out.Len() != 0 || diagnostics.String() != "Error: wait timed out after 80ms: context deadline exceeded\n" {
		t.Fatalf("wait: %q %q %v", out.String(), diagnostics.String(), err)
	}
}

func TestRunAndSplitWait(t *testing.T) {
	store, h, err := control.NewSessionControl(func(*http.Request) bool { return true }, control.TerminalCreator())
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	srv := httptest.NewServer(h)
	defer srv.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	run := func(args ...string) (string, string, error) {
		var out, diagnostics bytes.Buffer
		app := App{IO: IO{Stdout: &out, Stderr: &diagnostics}}
		err := app.Run(ctx, "spot", append([]string{"-S", srv.URL}, args...))
		return out.String(), diagnostics.String(), err
	}
	if _, _, err := run("new", "wait-test"); err != nil {
		t.Fatal(err)
	}
	for _, tt := range []struct {
		args       []string
		code       int
		diagnostic string
	}{
		{[]string{"focus", "-s", "wait-test"}, 2, "accepts 1 arg"},
		{[]string{"focus", "-s", "wait-test", "MissingWindowFixture"}, 3, "MissingWindowFixture"},
		{[]string{"send", "-s", "wait-test", "-b", "MissingBlockFixture", "marker"}, 3, "MissingBlockFixture"},
		{[]string{"window", "list", "-s", "MissingSessionFixture"}, 3, "MissingSessionFixture"},
	} {
		_, diagnostics, err := run(tt.args...)
		if ExitStatus(err) != tt.code || !strings.Contains(diagnostics, tt.diagnostic) {
			t.Fatalf("%v: %q status %d: %v", tt.args, diagnostics, ExitStatus(err), err)
		}
	}
	out, diagnostics, err := run("run", "--wait", "--session", "wait-test", "--shell=none", "--", "sh", "-c", "exit 0")
	if err != nil || !strings.HasPrefix(out, "block:") || diagnostics != "" {
		t.Fatalf("run: %q %q %v", out, diagnostics, err)
	}
	out, diagnostics, err = run("split", "--wait", "--json", "--session", "wait-test", "--shell=none", "--", "sh", "-c", "sleep .05; exit 2")
	var result struct {
		Blocks []string `json:"block_ids"`
	}
	if ExitStatus(err) != 2 || diagnostics != "Error: exit status 2\n" || json.Unmarshal([]byte(out), &result) != nil || len(result.Blocks) != 1 {
		t.Fatalf("split: %q %q %v", out, diagnostics, err)
	}
	out, diagnostics, err = run("run", "--wait", "--session", "wait-test", "--shell=none", "--", "sh", "-c", "kill -TERM $$")
	if ExitStatus(err) != 1 || diagnostics != "Error: signal: terminated\n" || !strings.HasPrefix(out, "block:") {
		t.Fatalf("run with signal: %q %q %v", out, diagnostics, err)
	}
	out, _, err = run("run", "--wait", "--session", "wait-test", "--shell=none", "--", "/nonexistent/spot-test-command")
	if err == nil || out != "" {
		t.Fatalf("failed creation: %q %v", out, err)
	}
	out, diagnostics, err = run("run", "-s", "wait-test", "--wait", "--", "true")
	if err != nil || !strings.HasPrefix(out, "block:") || diagnostics != "" {
		t.Fatalf("run with default shell: %q %q %v", out, diagnostics, err)
	}
	out, diagnostics, err = run("split", "-s", "wait-test", "--wait", "--", "sh", "-c", "sleep 0.5; exit 23")
	if ExitStatus(err) != 23 || diagnostics != "Error: exit status 23\n" || !strings.HasPrefix(out, "block:") {
		t.Fatalf("split with default shell: %q %q %v", out, diagnostics, err)
	}
}

func TestRunWaitOnHost(t *testing.T) {
	dir, err := os.MkdirTemp("", "spot-remote-")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(dir)
	socket := filepath.Join(dir, "guest.sock")
	listener, err := net.Listen("unix", socket)
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	authorize := func(*http.Request) bool { return true }
	guest, guestHandler, err := control.NewSessionControlRevision(authorize, control.PreviewRevision, control.TerminalCreator())
	if err != nil {
		t.Fatal(err)
	}
	defer guest.Close()
	guestServer := &http.Server{Handler: guestHandler}
	defer guestServer.Close()
	go guestServer.Serve(listener)

	local, handler, err := control.NewSessionControlRevision(authorize, control.PreviewRevision)
	if err != nil {
		t.Fatal(err)
	}
	defer local.Close()
	server := httptest.NewServer(handler)
	defer server.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	run := func(args ...string) (string, string, error) {
		var out, diagnostics bytes.Buffer
		app := App{IO: IO{Stdout: &out, Stderr: &diagnostics}}
		err := app.Run(ctx, "spot", append([]string{"-S", server.URL, "--autostart=false"}, args...))
		return out.String(), diagnostics.String(), err
	}
	for _, args := range [][]string{
		{"hosts", "add", "Guest", filepath.Join(dir, "missing.sock"), "unix://" + socket},
		{"api", "call", "session.create", `{"label":"fixture"}`},
	} {
		if out, diagnostics, err := run(args...); err != nil {
			t.Fatal(args, out, diagnostics, err)
		}
	}
	for _, command := range []string{"printf remote > marker; exit 23", "exit 23"} {
		out, diagnostics, err := run("run", "--wait", "--host", "Guest", "-s", "fixture", "--shell=none",
			"--cwd", dir, "--", "/bin/sh", "-c", command)
		if ExitStatus(err) != 23 || diagnostics != "Error: exit status 23\n" || !strings.HasPrefix(out, "block:") {
			t.Fatalf("remote run: %q %q %v", out, diagnostics, err)
		}
	}
	if got, err := os.ReadFile(filepath.Join(dir, "marker")); err != nil || string(got) != "remote" {
		t.Fatalf("marker: %q %v", got, err)
	}
	var listing struct {
		Sessions []struct {
			Label string `json:"label"`
		} `json:"sessions"`
	}
	raw, err := control.CallUnix(ctx, socket, "session.list", nil)
	if err != nil || json.Unmarshal(raw, &listing) != nil || len(listing.Sessions) != 1 || listing.Sessions[0].Label != "fixture (remote)" {
		t.Fatalf("remote session: %s %v", raw, err)
	}
}

func TestWaitChildExitStatus(t *testing.T) {
	for _, c := range []struct {
		payload string
		want    int
	}{
		{`{"exit_code":258}`, 2}, {`{"exit_code":0}`, 0}, {`{"exit_code":-1}`, 1}, {`{}`, 1},
	} {
		raw, code, err := waitResultForChildExit(json.RawMessage(c.payload))
		if err != nil || code != c.want || string(raw) != c.payload {
			t.Fatal(c, code, err)
		}
		if c.want != 0 {
			var result *quietExitError
			if !errors.As(waitExitError(code), &result) || result.ExitStatus() != c.want {
				t.Fatal(c)
			}
		}
	}
}

func TestHostControlEndpoint(t *testing.T) {
	for address, want := range map[string]string{
		"pair://abc":      "pair://abc",
		"127.0.0.1:7297":  "http://127.0.0.1:7297",
		"/path/spot.sock": "unix:///path/spot.sock",
	} {
		if got := hostControlEndpoint(address); got != want {
			t.Errorf("%q: got %q, want %q", address, got, want)
		}
	}
}

func TestHostCommandsOverFixture(t *testing.T) {
	store, h, err := control.NewSessionControl(func(*http.Request) bool { return true })
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	srv := httptest.NewServer(h)
	defer srv.Close()
	run := func(args ...string) string {
		t.Helper()
		var out bytes.Buffer
		root := NewRoot()
		root.SetOut(&out)
		root.SetArgs(append([]string{"-S", srv.URL}, args...))
		if err := root.Execute(); err != nil {
			t.Fatal(args, err)
		}
		return out.String()
	}
	run("hosts", "add", "Lab", "127.0.0.1:7297", "--icon", "star")
	raw := run("hosts", "list", "--json")
	if direct := run("hosts", "--json"); direct != raw {
		t.Fatal(direct, raw)
	}
	var listed hostsListOutput
	if err := json.Unmarshal([]byte(raw), &listed); err != nil || len(listed.Hosts) != 1 ||
		listed.Hosts[0].Host.field("icon") != "star" || listed.Hosts[0].From != "home" || listed.Hosts[0].Held ||
		!listed.Home.Reached || listed.Home.Endpoint != srv.URL || listed.Warnings == nil {
		t.Fatal(raw, err)
	}
	id := listed.Hosts[0].Host.field("id")
	run("hosts", "edit", "lab", "--label", "Studio", "--endpoint", "https://studio.example", "--icon=")
	raw = run("hosts", "list", "--json")
	listed = hostsListOutput{}
	if err := json.Unmarshal([]byte(raw), &listed); err != nil || len(listed.Hosts) != 1 || listed.Hosts[0].Host.field("id") != id ||
		listed.Hosts[0].Host.field("label") != "Studio" || listed.Hosts[0].Host["icon"] != nil || !strings.Contains(raw, "https://studio.example") {
		t.Fatal(raw, err)
	}
	run("hosts", "edit", "studio", "--endpoint", srv.URL)
	raw = run("hosts", "check", "STUDIO", "--json")
	var checked hostsCheckJSONOutput
	if err := json.Unmarshal([]byte(raw), &checked); err != nil || len(checked.Hosts) != 1 || checked.Hosts[0].Status != "reachable" || checked.Hosts[0].Endpoint != srv.URL {
		t.Fatal(raw, err)
	}
	nonRex := httptest.NewServer(http.NotFoundHandler())
	defer nonRex.Close()
	run("hosts", "edit", "studio", "--endpoint", nonRex.URL)
	if report := run("hosts", "check"); !strings.Contains(report, "down") || !strings.Contains(report, nonRex.URL) {
		t.Fatal(report)
	}
	run("hosts", "remove", "studio")
	listed = hostsListOutput{}
	if raw := run("hosts", "list", "--json"); json.Unmarshal([]byte(raw), &listed) != nil || listed.Hosts == nil || len(listed.Hosts) != 0 {
		t.Fatal(raw)
	}
	socket := filepath.Join(t.TempDir(), "spot.sock")
	run("hosts", "add", "Local", "unix://"+socket)
	run("hosts", "edit", "local", "--endpoint", socket)
	if raw := run("hosts", "list", "--json"); !strings.Contains(raw, socket) {
		t.Fatal(raw)
	}
}

func TestForwardListAndCloseOverFixture(t *testing.T) {
	var closed = make(chan string, 2)
	ok := func(body string) control.Method {
		return func(context.Context, json.RawMessage) (any, error) {
			return json.RawMessage(body), nil
		}
	}
	srv := httptest.NewServer(control.Control{
		Authorize: func(*http.Request) bool { return true },
		Methods: map[string]control.Method{
			"session.list": ok(`{"sessions":[{"session_id":"session:test","label":"test"}]}`),
			"session.list_blocks": ok(`{"blocks":[
				{"block_id":"block:orphan","creator_name":"com.superlogical.tunnel"},
				{"block_id":"block:away","creator_name":"com.superlogical.tunnel"},
				{"block_id":"block:shell","creator_name":"com.superlogical.terminal"}
			]}`),
			"session.list_clients": ok(`{"clients":[{"client_id":"client:lost","connection_state":"lost"}]}`),
			"com.superlogical.tunnel.info": func(_ context.Context, raw json.RawMessage) (any, error) {
				var req struct {
					ID string `json:"block_id"`
				}
				if err := json.Unmarshal(raw, &req); err != nil {
					return nil, err
				}
				if req.ID == "block:away" {
					return json.RawMessage(`{"flavor":"listen","address":"127.0.0.1:8081","connections":0,"last_owner":"client:lost"}`), nil
				}
				return json.RawMessage(`{"flavor":"listen","address":"127.0.0.1:8080","connections":0}`), nil
			},
			"block.close": func(_ context.Context, raw json.RawMessage) (any, error) {
				var req struct {
					ID string `json:"block_id"`
				}
				if err := json.Unmarshal(raw, &req); err != nil {
					return nil, err
				}
				closed <- req.ID
				return nil, nil
			},
		},
	})
	defer srv.Close()
	run := func(args ...string) (string, string, error) {
		var out, diagnostics bytes.Buffer
		cmd := NewRoot()
		cmd.SetOut(&out)
		cmd.SetErr(&diagnostics)
		cmd.SetArgs(append([]string{"-S", srv.URL, "forward"}, args...))
		err := cmd.Execute()
		return out.String(), diagnostics.String(), err
	}
	if out, warnings, err := run("ls", "--short=false"); err != nil || !strings.Contains(out, "127.0.0.1:8080") || !strings.Contains(out, "away") || !strings.Contains(warnings, "1 forward has no client") {
		t.Fatalf("list: %s, %s, %v", out, warnings, err)
	}
	var aliasOut bytes.Buffer
	alias := NewRoot()
	alias.SetOut(&aliasOut)
	alias.SetErr(io.Discard)
	alias.SetArgs([]string{"-S", srv.URL, "fwd", "list", "--json"})
	var result struct {
		Forwards []forwardListRow `json:"forwards"`
	}
	if err := alias.Execute(); err != nil || json.Unmarshal(aliasOut.Bytes(), &result) != nil || len(result.Forwards) != 2 {
		t.Fatalf("fwd list: %q, %v", aliasOut.String(), err)
	}
	if _, _, err := run("close", "orphan", "shell"); ExitStatus(err) != 3 || len(closed) != 0 {
		t.Fatalf("invalid selection: %v, %d closed", err, len(closed))
	}
	if _, _, err := run("close", "--orphaned"); err != nil || len(closed) != 1 {
		t.Fatalf("orphan cleanup: %v, %d closed", err, len(closed))
	}
	if got := <-closed; got != "block:orphan" {
		t.Fatalf("closed %s", got)
	}
}

func TestOpenURLOverFixture(t *testing.T) {
	handler := control.Control{
		Authorize: func(*http.Request) bool { return true },
		Methods: map[string]control.Method{
			"client.list": func(context.Context, json.RawMessage) (any, error) {
				return json.RawMessage(`{"clients":[{"client_id":"client:test","info":{"kind":"app","label":"studio"}}]}`), nil
			},
			"client.perform": func(_ context.Context, raw json.RawMessage) (any, error) {
				var got struct {
					ClientID string            `json:"client_id"`
					Action   string            `json:"action"`
					Args     map[string]string `json:"args"`
				}
				if err := json.Unmarshal(raw, &got); err != nil {
					return nil, err
				}
				if got.ClientID != "client:test" || got.Action != "client.url.open" || got.Args["url"] != "https://example.com/path" {
					t.Errorf("unexpected perform request: %s", raw)
				}
				return nil, nil
			},
		},
	}
	srv := httptest.NewServer(handler)
	defer srv.Close()
	cmd := NewRoot()
	cmd.SetArgs(append([]string{"-S", srv.URL, "-C", "studio"}, ProgramArgs("/usr/local/bin/spot-open", []string{"https://example.com/path"})...))
	if err := cmd.Execute(); err != nil {
		t.Fatal(err)
	}
}

func TestClientCommandsOverFixture(t *testing.T) {
	store, handler, err := control.NewSessionControl(func(*http.Request) bool { return true })
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	srv := httptest.NewServer(handler)
	defer srv.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	client, err := control.OpenControl(ctx, srv.URL+"/api/control", nil)
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	if _, err := client.Call(ctx, "client.set_label", json.RawMessage(`{"label":"studio"}`)); err != nil {
		t.Fatal(err)
	}
	run := func(args ...string) string {
		t.Helper()
		var out bytes.Buffer
		root := NewRoot()
		root.SetOut(&out)
		root.SetArgs(append([]string{"-S", srv.URL}, args...))
		if err := root.ExecuteContext(ctx); err != nil {
			t.Fatal(err)
		}
		return out.String()
	}
	if out := run("client", "ls", "--json"); !strings.Contains(out, `"label":"studio"`) {
		t.Fatal(out)
	}
	if out := run("client", "ls"); !strings.Contains(out, "studio") || !strings.Contains(out, "anonymous over tcp") {
		t.Fatal(out)
	}
	if out := run("__complete", "--client", "stu"); !strings.Contains(out, "studio") {
		t.Fatal(out)
	}
	if out := run("-C", "studio", "client", "inspect", "--json"); !strings.Contains(out, `"label":"studio"`) {
		t.Fatal(out)
	}
	if _, err := client.Call(ctx, "client.keymap", json.RawMessage(`{"actions":[{"name":"pane.split","title":"Split Pane","args":{"type":"object","properties":{"direction":{"type":"string"},"label":{"type":"string"}}}}]}`)); err != nil {
		t.Fatal(err)
	}
	if out := run("-C", "studio", "actions", "--json"); !strings.Contains(out, `"name":"pane.split"`) {
		t.Fatal(out)
	}
	var out bytes.Buffer
	root := NewRoot()
	root.SetOut(&out)
	root.SetIn(strings.NewReader(`{
		"defaults":[{"name":"default","bindings":[{"keys":["ctrl+b"],"action":"base"},{"keys":["ctrl+b","c"],"action":"sequence"}]}],
		"overrides":[{"name":"settings","removals":[{"keys":["ctrl+b"]},{"keys":["left"],"mode":"resize"}],
		"bindings":[{"keys":["ctrl+b"],"action":"custom","source":"ignored"}]}],
		"server_actions":"none"
	}`))
	root.SetArgs([]string{"-S", srv.URL, "keymap", "--request", "-", "--json"})
	if err := root.ExecuteContext(ctx); err != nil {
		t.Fatal(err)
	}
	var view keymapResult
	if err := json.Unmarshal(out.Bytes(), &view); err != nil {
		t.Fatal(err)
	}
	if len(view.Bindings) != 2 || view.Bindings[0].Action != "custom" || view.Bindings[0].Source != "settings" || view.Bindings[1].Action != "sequence" ||
		len(view.Modes) != 1 || view.Modes[0].Name != "resize" || len(view.Modes[0].Blocked) != 1 || strings.Contains(out.String(), `"actions"`) {
		t.Fatal(out.String())
	}
	action := NewRoot()
	var result bytes.Buffer
	action.SetOut(&result)
	action.SetArgs([]string{"-S", srv.URL, "-C", "studio", "do", "pane.split", "direction=right", "label=123", "--json"})
	done := make(chan error, 1)
	go func() { done <- action.ExecuteContext(ctx) }()
	event, err := client.ReadEvent(ctx)
	if err != nil || event.Method != "client_perform_requested" {
		t.Fatal(event, err)
	}
	var request struct {
		CallID string            `json:"call_id"`
		Action string            `json:"action"`
		Args   map[string]string `json:"args"`
	}
	if err := json.Unmarshal(event.Payload, &request); err != nil || request.CallID == "" || request.Action != "pane.split" || request.Args["direction"] != "right" {
		t.Fatal(string(event.Payload), err)
	}
	if request.Args["label"] != "123" {
		t.Fatal(string(event.Payload))
	}
	reply, err := json.Marshal(map[string]string{"call_id": request.CallID, "result": "split"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := control.CallWithPayload(ctx, srv.URL+"/api/control", "client.reply", reply, nil); err == nil || !strings.Contains(err.Error(), "not_found") {
		t.Fatalf("unrelated connection could reply: %v", err)
	}
	if _, err := client.Call(ctx, "client.reply", reply); err != nil {
		t.Fatal(err)
	}
	if err := <-done; err != nil || result.String() != "\"split\"\n" {
		t.Fatal(result.String(), err)
	}
	if _, err := client.Call(ctx, "client.reply", reply); err == nil || !strings.Contains(err.Error(), "not_found") {
		t.Fatalf("repeated reply was accepted: %v", err)
	}
}

type eventStopWriter struct {
	bytes.Buffer
	ready    chan struct{}
	cancel   context.CancelFunc
	sawEvent bool
}

func (w *eventStopWriter) Write(p []byte) (int, error) {
	n, err := w.Buffer.Write(p)
	if !w.sawEvent && bytes.Contains(p, []byte(`"type":"session_created"`)) {
		w.sawEvent = true
		close(w.ready)
		w.cancel()
	}
	return n, err
}

func TestDocumentedCommandInventory(t *testing.T) {
	raw, err := os.ReadFile("testdata/cli-inventory.json")
	if err != nil {
		t.Fatal(err)
	}
	var inventory struct {
		Commands map[string]json.RawMessage `json:"commands"`
	}
	if err := json.Unmarshal(raw, &inventory); err != nil {
		t.Fatal(err)
	}
	root := NewRoot()
	for path := range inventory.Commands {
		if path == "rex" {
			continue
		}
		cmd, remaining, err := root.Find(strings.Fields(path))
		if err != nil || len(remaining) > 0 || cmd.CommandPath() != "spot "+path {
			t.Fatalf("missing %s: %v (%v)", path, remaining, err)
		}
	}
}

func TestTerminfoShow(t *testing.T) {
	root := NewRoot()
	var out bytes.Buffer
	root.SetOut(&out)
	root.SetArgs([]string{"terminfo", "show"})
	if err := root.Execute(); err != nil {
		t.Fatal(err)
	}
	if text := out.String(); text != terminfoSource || !strings.Contains(text, "\nxterm-rex|") {
		t.Fatal("missing xterm-rex terminfo source")
	}
}

func TestTerminfoSetupEntryOnly(t *testing.T) {
	if _, err := exec.LookPath("tic"); err != nil {
		t.Skip(err)
	}
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	directory := filepath.Join(home, ".terminfo")
	run := func(flags ...string) string {
		t.Helper()
		root := NewRoot()
		var out bytes.Buffer
		root.SetOut(&out)
		root.SetArgs(append([]string{"terminfo", "setup", "--entry-only", "--json"}, flags...))
		if err := root.Execute(); err != nil {
			t.Fatal(err)
		}
		return out.String()
	}
	if dry := run("--dry-run"); !strings.Contains(dry, `"status":"would_install"`) {
		t.Fatal(dry)
	}
	if _, err := os.Stat(directory); !errors.Is(err, os.ErrNotExist) {
		t.Fatal(err)
	}
	if result := run(); !strings.Contains(result, `"status":"installed"`) {
		t.Fatal(result)
	}
	for _, path := range []string{"x/xterm-rex", "78/xterm-rex"} {
		if info, err := os.Stat(filepath.Join(directory, path)); err == nil && info.Size() > 0 {
			return
		}
	}
	t.Fatal("compiled xterm-rex not installed")
}

func TestTerminfoStatus(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("SPOT_TERM", "auto")
	run := func(flags ...string) string {
		t.Helper()
		cmd := NewRoot()
		var out bytes.Buffer
		cmd.SetOut(&out)
		cmd.SetArgs(append([]string{"terminfo", "status"}, flags...))
		if err := cmd.Execute(); err != nil {
			t.Fatal(err)
		}
		return out.String()
	}
	if got := run("--json"); !strings.Contains(got, `"term":"xterm-256color"`) {
		t.Fatal(got)
	}
	dir := filepath.Join(home, ".terminfo", "78")
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "xterm-rex"), []byte("entry"), 0600); err != nil {
		t.Fatal(err)
	}
	if got := run("--json"); !strings.Contains(got, `"term":"xterm-rex"`) {
		t.Fatal(got)
	}
	t.Setenv("SPOT_TERM", "xterm-256color")
	t.Setenv("TERM_PROGRAM", "spot")
	t.Setenv("TERM", "xterm-rex")
	if got := run(); !strings.Contains(got, "TERM=xterm-256color (SPOT_TERM override)") || !strings.Contains(got, "it was given TERM=xterm-rex") {
		t.Fatal(got)
	}
}

func TestTerminfoHostInstallAndForget(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("PATH", dir)
	t.Setenv("XDG_CONFIG_HOME", dir)
	ssh := `#!/bin/sh
[ "$1" = -T ] || exit 1
for arg do
    [ "$arg" != work@example.test ] || break
done
[ "$arg" = work@example.test ] || exit 1
IFS= read -r input || exit 1
printf '%s\n' rex-terminfo-installed
`
	if err := os.WriteFile(filepath.Join(dir, "ssh"), []byte(ssh), 0700); err != nil {
		t.Fatal(err)
	}
	run := func(args ...string) string {
		t.Helper()
		var output bytes.Buffer
		app := App{IO: IO{Stdout: &output}}
		if err := app.Run(context.Background(), "spot", append([]string{"terminfo", "host"}, args...)); err != nil {
			t.Fatal(err)
		}
		return strings.TrimSpace(output.String())
	}
	run("install", "work@example.test", "--", "-p", "2222")
	if got := run("ls", "--json"); got != `["example.test"]` {
		t.Fatal(got)
	}
	run("forget", "EXAMPLE.TEST")
	if got := run("ls", "--json"); got != "[]" {
		t.Fatal(got)
	}
}

func TestCompletionCommands(t *testing.T) {
	for _, shell := range []string{"bash", "zsh", "fish", "powershell", "nu"} {
		root := NewRoot()
		var out bytes.Buffer
		root.SetOut(&out)
		root.SetArgs([]string{"completion", shell})
		if err := root.Execute(); err != nil || !strings.Contains(out.String(), "spot") {
			t.Fatalf("%s: %v", shell, err)
		}
		if shell == "nu" && !strings.Contains(out.String(), "^spot __complete ...$args") {
			t.Fatal("Nushell completion does not call the Cobra completion protocol")
		}
	}
}

func TestFileCopyCommandsOverFixture(t *testing.T) {
	local, remote := t.TempDir(), t.TempDir()
	store, h, err := control.NewSessionControl(func(*http.Request) bool { return true }, control.FilesystemCreator(remote))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	srv := httptest.NewServer(h)
	defer srv.Close()
	input, output := filepath.Join(local, "input"), filepath.Join(local, "output")
	if err := os.WriteFile(input, []byte("byte stream"), 0600); err != nil {
		t.Fatal(err)
	}
	for _, argv := range [][]string{{"cp", input, ":uploaded"}, {"cp", ":uploaded", output}} {
		root := NewRoot()
		root.SetArgs(append([]string{"-S", srv.URL}, argv...))
		if err := root.Execute(); err != nil {
			t.Fatal(err)
		}
	}
	result, err := os.ReadFile(output)
	if err != nil || string(result) != "byte stream" {
		t.Fatal(string(result), err)
	}
	var progress bytes.Buffer
	cp := NewRoot()
	cp.SetErr(&progress)
	cp.SetArgs([]string{"-S", srv.URL, "cp", "--progress", ":uploaded", filepath.Join(local, "with-progress")})
	if err := cp.Execute(); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(progress.String(), "11 B / 11 B, 1 / 1 entries") {
		t.Fatalf("missing completed copy progress: %q", progress.String())
	}
	tree := filepath.Join(remote, "tree")
	if err := os.MkdirAll(filepath.Join(tree, "nested", "empty"), 0750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(tree, "nested", "input"), []byte("nested bytes"), 0600); err != nil {
		t.Fatal(err)
	}
	copyTree := func(dst string) error {
		root := NewRoot()
		root.SetArgs([]string{"-S", srv.URL, "cp", "-r", ":tree", dst})
		return root.Execute()
	}
	if err := copyTree(local); err != nil {
		t.Fatal(err)
	}
	if data, err := os.ReadFile(filepath.Join(local, "tree", "nested", "input")); err != nil || string(data) != "nested bytes" {
		t.Fatal(string(data), err)
	}
	if empty, err := os.ReadDir(filepath.Join(local, "tree", "nested", "empty")); err != nil || len(empty) != 0 {
		t.Fatal(empty, err)
	}
	if err := copyTree(local); !errors.Is(err, os.ErrExist) {
		t.Fatalf("expected destination conflict: %v", err)
	}
	if err := os.Symlink("input", filepath.Join(tree, "nested", "link")); err != nil {
		t.Fatal(err)
	}
	linked := filepath.Join(local, "linked")
	if err := copyTree(linked); err != nil {
		t.Fatal(err)
	}
	if got, err := os.Readlink(filepath.Join(linked, "nested", "link")); err != nil || got != "input" {
		t.Fatal(got, err)
	}
	root := NewRoot()
	root.SetArgs([]string{"-S", srv.URL, "cp", "-r", linked, ":reuploaded"})
	if err := root.Execute(); err != nil {
		t.Fatal(err)
	}
	if got, err := os.Readlink(filepath.Join(remote, "reuploaded", "nested", "link")); err != nil || got != "input" {
		t.Fatal(got, err)
	}
	if got, err := os.ReadFile(filepath.Join(remote, "reuploaded", "nested", "link")); err != nil || string(got) != "nested bytes" {
		t.Fatal(string(got), err)
	}
	raw, err := control.Call(context.Background(), srv.URL+"/api/control", "session.list", nil)
	if err != nil || strings.Contains(string(raw), "session:") {
		t.Fatal(string(raw), err)
	}
}

func TestRecursiveUploadOverUnix(t *testing.T) {
	dir, err := os.MkdirTemp("", "spot-cp-")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(dir)
	socket := filepath.Join(dir, "ws.sock")
	listener, err := net.Listen("unix", socket)
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	remote := t.TempDir()
	store, handler, err := control.NewSessionControl(func(*http.Request) bool { return true }, control.FilesystemCreator(remote))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	server := &http.Server{Handler: handler}
	defer server.Close()
	go server.Serve(listener)
	source := t.TempDir()
	if err := os.WriteFile(filepath.Join(source, "file"), []byte("unix copy"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("file", filepath.Join(source, "link")); err != nil {
		t.Fatal(err)
	}
	cmd := NewRoot()
	cmd.SetArgs([]string{"-S", "unix://" + socket, "cp", "-r", source, ":copied"})
	if err := cmd.Execute(); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(remote, "copied", "link")
	if got, err := os.Readlink(link); err != nil || got != "file" {
		t.Fatal(got, err)
	}
	if got, err := os.ReadFile(link); err != nil || string(got) != "unix copy" {
		t.Fatal(string(got), err)
	}
}

func TestFocusMoveCloseCommandsOverFixture(t *testing.T) {
	store, h, err := control.NewSessionControl(func(*http.Request) bool { return true },
		session.WithCreator("com.superlogical.terminal", func(context.Context, session.BlockRecord) (session.BlockImplementation, error) {
			return callableFixture{}, nil
		}))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	srv := httptest.NewServer(h)
	defer srv.Close()
	run := func(args ...string) string {
		t.Helper()
		var out bytes.Buffer
		root := NewRoot()
		root.SetOut(&out)
		root.SetArgs(append([]string{"-S", srv.URL}, args...))
		if err := root.Execute(); err != nil {
			t.Fatal(args, err)
		}
		return strings.TrimSpace(out.String())
	}
	run("new", "work", "--window", "first")
	run("block", "rename", "left")
	run("split", "--split", "right", "--label", "right")
	run("focus", "left")
	run("focus", "left", "--wrap")
	run("block", "rename", "wrapped")
	run("move", "wrapped", "below", "left", "--ratio", "30")
	run("block", "close", "wrapped")
	newID := run("block", "new", "com.superlogical.terminal.shell")
	if !strings.HasPrefix(newID, "block:") {
		t.Fatal(newID)
	}
	run("block", "close", newID)
	raw := run("block", "ls", "--json")
	if strings.Contains(raw, "wrapped") || strings.Contains(raw, newID) || !strings.Contains(raw, "left") {
		t.Fatal(raw)
	}
	run("window", "new", "second")
	run("window", "move", "second", "--index", "1")
	if raw := run("window", "inspect", "1", "--json"); !strings.Contains(raw, `"label":"second"`) {
		t.Fatal(raw)
	}
	if raw := run("session", "inspect", "work", "--json"); !strings.Contains(raw, `"clients":[]`) || !strings.Contains(raw, `"label":"first"`) {
		t.Fatal(raw)
	}
	if summary := run("session", "inspect", "work"); !strings.Contains(summary, "label: work") || !strings.Contains(summary, "windows: 2") || !strings.Contains(summary, "clients: 0") {
		t.Fatalf("unexpected session summary: %q", summary)
	}
}

type terminalIOFixture struct {
	fixtureBlock
	text string
}

func (f *terminalIOFixture) BlockInput(_ context.Context, kind string, raw json.RawMessage) error {
	if kind != "key" {
		return &session.MethodNotFoundError{Method: kind}
	}
	var key sendKey
	if err := json.Unmarshal(raw, &key); err != nil {
		return err
	}
	f.text += "[" + key.Key + " " + key.Mods + " " + key.Action + "]"
	return nil
}

func (f *terminalIOFixture) CallAPI(_ context.Context, method string, raw json.RawMessage) (any, error) {
	switch method {
	case "write":
		var args struct {
			Data string `json:"data"`
		}
		if err := json.Unmarshal(raw, &args); err != nil {
			return nil, err
		}
		f.text += args.Data
		return map[string]int{"bytes_written": len(args.Data)}, nil
	case "format":
		return map[string]any{"id": 9, "content": f.text[:len(f.text)-1]}, nil
	case "blob_read":
		var args struct {
			Offset int `json:"offset"`
		}
		if err := json.Unmarshal(raw, &args); err != nil {
			return nil, err
		}
		return map[string]any{"eof": true, "data": f.text[args.Offset:]}, nil
	}
	return nil, &session.MethodNotFoundError{Method: method}
}

func TestTerminalIOOverFixture(t *testing.T) {
	store, h, err := control.NewSessionControl(func(*http.Request) bool { return true },
		session.WithCreator("com.superlogical.terminal", func(context.Context, session.BlockRecord) (session.BlockImplementation, error) {
			return &terminalIOFixture{}, nil
		}))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	srv := httptest.NewServer(h)
	defer srv.Close()
	run := func(input string, args ...string) string {
		t.Helper()
		var out bytes.Buffer
		root := NewRoot()
		root.SetOut(&out)
		root.SetIn(strings.NewReader(input))
		root.SetArgs(append([]string{"-S", srv.URL}, args...))
		if err := root.Execute(); err != nil {
			t.Fatal(args, err)
		}
		return out.String()
	}
	run("", "new", "work", "--window", "first")
	input := strings.Repeat("x", (32<<10)-1) + "é!"
	run(input, "block", "send")
	run("", "send", "?")
	run("", "send-key", "ctrl+[KeyQ]")
	run("", "block", "send-key", "--action", "repeat", "shift+left")
	if result := run("", "capture", "--trim"); result != input+"?[key_q ctrl press][key_q ctrl release][arrow_left shift repeat]\n" {
		t.Fatalf("unexpected capture size: %d", len(result))
	}
	if result := run("", "actions", "--json"); !strings.Contains(result, `"name":"com.superlogical.terminal.write"`) || !strings.Contains(result, `"name":"com.superlogical.terminal.reset"`) {
		t.Fatal(result)
	}
	if result := run("", "do", "com.superlogical.terminal.write", "--args", `{"data":"action!"}`, "--json"); result != "{\"bytes_written\":7}\n" {
		t.Fatal(result)
	}
	id := strings.TrimSpace(run("", "session", "ls", "--quiet", "--short=false"))
	key, err := json.Marshal(map[string]any{"session_id": id, "key": sendKey{Key: "key_a", Action: "press", Codepoint: 'a', Text: "a"}})
	if err != nil {
		t.Fatal(err)
	}
	if result := run("", "api", "call", "client.key", string(key)); result != "{\"handled\":false}\n" {
		t.Fatal(result)
	}
	if result := run("", "capture", "--trim"); result != input+"?[key_q ctrl press][key_q ctrl release][arrow_left shift repeat]action![key_a  press]\n" {
		t.Fatalf("unexpected capture size: %d", len(result))
	}
}

func TestPlacementListCommands(t *testing.T) {
	registry, err := control.NewRegistry()
	if err != nil {
		t.Fatal(err)
	}
	server := httptest.NewServer(control.Control{Registry: registry, Authorize: func(*http.Request) bool { return true }, Methods: map[string]control.Method{
		"session.list": func(_ context.Context, _ json.RawMessage) (any, error) {
			return map[string]any{"sessions": []listSession{{ID: "session:test", Label: "work"}, {ID: "session:gone", Label: "gone"}}}, nil
		},
		"session.view": func(_ context.Context, raw json.RawMessage) (any, error) {
			if strings.Contains(string(raw), "session:gone") {
				return nil, errors.New("session_not_found")
			}
			return map[string]any{"windows": []map[string]string{{"window_id": "window:12345678"}}}, nil
		},
		"session.list_blocks": func(_ context.Context, _ json.RawMessage) (any, error) {
			return map[string]any{"blocks": []map[string]string{{"block_id": "block:87654321", "window_id": "window:12345678"}, {"block_id": "block:00000000", "window_id": "window:other"}}}, nil
		},
		"block_creator.list": func(_ context.Context, _ json.RawMessage) (any, error) {
			return json.RawMessage(`{"creators":[{"flavors":[{"flavor":"demo.shell","title":"Shell","description":"Run a shell"}]}]}`), nil
		},
	}})
	defer server.Close()
	for _, test := range []struct {
		args []string
		want string
	}{
		{[]string{"window", "ls", "-s", "work", "-q"}, "12345678\n"},
		{[]string{"window", "ls", "--all", "-q"}, "12345678\n"},
		{[]string{"block", "ls", "-s", "session:test", "-w", "12345678", "-q"}, "87654321\n"},
		{[]string{"block", "types"}, "FLAVOR      TITLE  DESCRIPTION\ndemo.shell  Shell  Run a shell\n"},
	} {
		root := NewRoot()
		var out bytes.Buffer
		root.SetOut(&out)
		root.SetArgs(append(test.args, "-S", server.URL))
		if err := root.Execute(); err != nil || out.String() != test.want {
			t.Fatalf("%v: %q %v", test.args, out.String(), err)
		}
	}
	t.Setenv("SPOT_SESSION", "")
	root := NewRoot()
	root.SetArgs([]string{"-S", server.URL, "window", "ls", "--json"})
	if err := root.Execute(); err == nil || !strings.Contains(err.Error(), "--json requires one session. Pass -s SESSION") {
		t.Fatal(err)
	}
}

type fixtureBlock struct{}

func (fixtureBlock) Close() error { return nil }

func TestPlacementChangesOverSessionControl(t *testing.T) {
	store, handler, err := control.NewSessionControl(func(*http.Request) bool { return true },
		session.WithCreator("fixture", func(context.Context, session.BlockRecord) (session.BlockImplementation, error) {
			return fixtureBlock{}, nil
		}))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	server := httptest.NewServer(handler)
	defer server.Close()
	run := func(args ...string) string {
		t.Helper()
		root := NewRoot()
		var out bytes.Buffer
		root.SetOut(&out)
		root.SetArgs(append(args, "-S", server.URL))
		if err := root.Execute(); err != nil {
			t.Fatalf("%v: %v", args, err)
		}
		return out.String()
	}
	run("api", "call", "session.create", `{"label":"work","initial_windows":[{"window_label":"first","layout":{"block":{"flavor":"fixture.Shell","label":"editor"}}},{"window_label":"second","layout":{"block":{"flavor":"fixture.Shell","label":"logs"}}}]}`)
	run("session", "rename", "work", "project")
	if sessions := run("session", "ls"); !strings.Contains(sessions, "LABEL") || !strings.Contains(sessions, "project") {
		t.Fatalf("missing session list: %q", sessions)
	}
	run("window", "rename", "-s", "project", "first", "main")
	run("window", "focus", "-s", "project", "main")
	run("block", "swap", "-s", "project", "editor", "logs")
	run("block", "focus", "-s", "project", "logs")
	run("block", "rename", "-s", "project", "-w", "main", "logs", "output")
	windows := strings.Fields(run("window", "ls", "-q", "-s", "project"))
	if len(windows) != 2 {
		t.Fatal(windows)
	}
	result := run("block", "ls", "-s", "project", "-w", windows[0], "--json")
	if !strings.Contains(result, `"label":"output"`) || strings.Contains(result, `"label":"editor"`) {
		t.Fatal(result)
	}
	if table := run("block", "ls", "-s", "project"); !strings.Contains(table, "PLACEMENT") || !strings.Contains(table, "output") {
		t.Fatalf("unexpected block table: %q", table)
	}
	if table := run("window", "ls", "--all"); !strings.Contains(table, "SESSION") || !strings.Contains(table, "BLOCKS") || !strings.Contains(table, "main") {
		t.Fatalf("unexpected window table: %q", table)
	}
}

func TestNewSessionCommandOverFixture(t *testing.T) {
	options := make(chan json.RawMessage, 1)
	store, handler, err := control.NewSessionControl(func(*http.Request) bool { return true },
		session.WithCreator("com.superlogical.terminal", func(_ context.Context, r session.BlockRecord) (session.BlockImplementation, error) {
			options <- r.Options
			return fixtureBlock{}, nil
		}))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	server := httptest.NewServer(handler)
	defer server.Close()
	root := NewRoot()
	var out bytes.Buffer
	root.SetOut(&out)
	root.SetArgs([]string{"new", "work", "-S", server.URL, "--window", "shell", "--cwd", "/fixture", "--", "echo", "--flag"})
	if err := root.Execute(); err != nil || !strings.HasPrefix(out.String(), "session:") {
		t.Fatal(out.String(), err)
	}
	select {
	case data := <-options:
		var got struct {
			Cwd     string
			Command []string
			Login   bool
		}
		if err := json.Unmarshal(data, &got); err != nil || got.Cwd != "/fixture" || strings.Join(got.Command, " ") != "echo --flag" {
			t.Fatal(string(data), err)
		}
		if !got.Login {
			t.Fatal("explicit command did not request a login shell")
		}
	default:
		t.Fatal("fixture creator was not called")
	}
}

func TestTerminalPlacementOverFixture(t *testing.T) {
	for _, tc := range []struct {
		args []string
		want string
	}{
		{[]string{"run", "echo"}, "command arguments must follow --"},
		{[]string{"run", "--"}, "command is required after --"},
	} {
		root := NewRoot()
		root.SetArgs(tc.args)
		if err := root.Execute(); err == nil || err.Error() != tc.want {
			t.Fatal(tc.args, err)
		}
	}
	store, handler, err := control.NewSessionControl(func(*http.Request) bool { return true },
		session.WithCreator("com.superlogical.terminal", func(context.Context, session.BlockRecord) (session.BlockImplementation, error) {
			return fixtureBlock{}, nil
		}))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	server := httptest.NewServer(handler)
	defer server.Close()
	run := func(args ...string) string {
		t.Helper()
		var out bytes.Buffer
		root := NewRoot()
		root.SetOut(&out)
		root.SetArgs(append([]string{"-S", server.URL}, args...))
		if err := root.Execute(); err != nil {
			t.Fatal(err)
		}
		return strings.TrimSpace(out.String())
	}
	id := run("new", "work", "--window", "main")
	window := run("window", "new", "logs", "-s", "work", "--focus=false", "--", "tail", "-f", "logs")
	block := run("split", "-s", "work", "--split=below", "--ratio", "25", "--label", "tasks")
	run("zoom", "-s", "work", "tasks", "--on")
	if view := run("api", "call", "session.view", "--session", id); !strings.Contains(view, `"zoomed_block_id":"`+block+`"`) {
		t.Fatal(view)
	}
	run("zoom", "-s", "work", "tasks")
	if view := run("api", "call", "session.view", "--session", id); strings.Contains(view, `"zoomed_block_id":"`+block+`"`) {
		t.Fatal(view)
	}
	run("run", "-s", "work", "--label", "standalone", "--", "echo", "hello")
	var view struct {
		Windows []struct {
			WindowID string `json:"window_id"`
			Focused  string `json:"focused_block_id"`
			Layers   []struct {
				Layout struct {
					Split *struct {
						Direction string
						Ratio     float64
					}
				}
			}
		}
	}
	if err := json.Unmarshal([]byte(run("api", "call", "session.view", "--session", id)), &view); err != nil {
		t.Fatal(err)
	}
	if len(view.Windows) != 3 || view.Windows[1].WindowID != window || view.Windows[0].Focused != block {
		t.Fatal(view)
	}
	split := view.Windows[0].Layers[0].Layout.Split
	if split == nil || split.Direction != "vertical" || split.Ratio != .75 {
		t.Fatal(split)
	}
}

type callableFixture struct{ fixtureBlock }

func (callableFixture) CallAPI(_ context.Context, method string, payload json.RawMessage) (any, error) {
	var args struct{ Data string }
	if err := json.Unmarshal(payload, &args); err != nil {
		return nil, err
	}
	return map[string]int{"bytes_written": len(args.Data)}, nil
}

func TestCallAndCloseCommandsOverFixture(t *testing.T) {
	store, handler, err := control.NewSessionControl(func(*http.Request) bool { return true },
		session.WithCreator("com.superlogical.terminal", func(context.Context, session.BlockRecord) (session.BlockImplementation, error) {
			return callableFixture{}, nil
		}))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	server := httptest.NewServer(handler)
	defer server.Close()
	run := func(args ...string) (string, error) {
		var out bytes.Buffer
		root := NewRoot()
		root.SetOut(&out)
		root.SetIn(strings.NewReader(`{"data":"abc"}`))
		root.SetArgs(append([]string{"-S", server.URL}, args...))
		err := root.Execute()
		return out.String(), err
	}
	if _, err := run("new", "work", "--window", "shell"); err != nil {
		t.Fatal(err)
	}
	if out, err := run("block", "call", "-s", "work", "write", "-"); err != nil || strings.TrimSpace(out) != `{"bytes_written":3}` {
		t.Fatal(out, err)
	}
	if out, err := run("block", "inspect", "-s", "work", "--json"); err != nil || !strings.Contains(out, `"write":{"description"`) {
		t.Fatal(out, err)
	}
	if _, err := run("new", "spare"); err != nil {
		t.Fatal(err)
	}
	if _, err := run("session", "move", "spare", "--index", "1"); err != nil {
		t.Fatal(err)
	}
	if out, err := run("session", "ls", "--json"); err != nil || strings.Index(out, `"label":"spare"`) < 0 || strings.Index(out, `"label":"spare"`) > strings.Index(out, `"label":"work"`) {
		t.Fatal(out, err)
	}
	if _, err := run("session", "kill", "work", "missing"); err == nil {
		t.Fatal("expected a missing session error")
	}
	if _, err := run("window", "close", "-s", "work", "shell"); err != nil {
		t.Fatal(err)
	}
	if _, err := run("window", "close", "-s", "work", "shell"); err == nil {
		t.Fatal("window was not closed")
	}
	if _, err := run("kill", "work"); err != nil {
		t.Fatal(err)
	}
	if _, err := run("kill", "work"); err == nil {
		t.Fatal("session was not destroyed")
	}
}

func TestAPIDiscoveryAndAttachedCall(t *testing.T) {
	registry, err := control.NewRegistry()
	if err != nil {
		t.Fatal(err)
	}
	calls := make(chan string, 4)
	handler := func(name string) control.Method {
		return func(_ context.Context, args json.RawMessage) (any, error) {
			calls <- name + ":" + string(args)
			return map[string]bool{"ok": true}, nil
		}
	}
	server := httptest.NewServer(control.Control{Registry: registry, Authorize: func(*http.Request) bool { return true },
		Methods: map[string]control.Method{"session.attach": handler("attach"), "session.view": handler("view")}})
	defer server.Close()
	run := func(args ...string) string {
		t.Helper()
		root := NewRoot()
		var out bytes.Buffer
		root.SetOut(&out)
		root.SetArgs(append([]string{"-S", server.URL}, args...))
		if err := root.Execute(); err != nil {
			t.Fatal(err)
		}
		return out.String()
	}
	if names := run("api", "list", "--quiet"); len(strings.Fields(names)) != 107 {
		t.Fatalf("discovery: %q", names)
	}
	if list := run("api", "list"); !strings.Contains(list, "API methods\n") || !strings.Contains(list, "Block methods\n") || !strings.Contains(list, "session.view") {
		t.Fatalf("missing grouped method list: %q", list)
	}
	if result := run("api", "describe", "session.view", "--json"); !json.Valid([]byte(result)) {
		t.Fatal(result)
	}
	if description := run("api", "describe", "session.view"); !strings.Contains(description, "Input schema:") || !strings.Contains(description, "Request example:") {
		t.Fatalf("missing method details: %q", description)
	}
	invalid := NewRoot()
	invalid.SetArgs([]string{"api", "describe", "session view"})
	if err := invalid.Execute(); err == nil || !strings.Contains(err.Error(), "contain whitespace") {
		t.Fatalf("invalid method name: %v", err)
	}
	if result := run("api", "call", "session.view", "--session", "session:fixture"); result != "{\"ok\":true}\n" {
		t.Fatal(result)
	}
	for _, want := range []string{`attach:{"session_id":"session:fixture"}`, `view:{"session_id":"session:fixture"}`} {
		select {
		case result := <-calls:
			if result != want {
				t.Fatal(result)
			}
		default:
			t.Fatal("missing call")
		}
	}
}

func TestDoLuaScriptOverFixture(t *testing.T) {
	originalDir, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chdir(t.TempDir()); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := os.Chdir(originalDir); err != nil {
			t.Error(err)
		}
	})
	server := httptest.NewServer(control.Control{
		Authorize: func(*http.Request) bool { return true },
		Methods: map[string]control.Method{
			"session.list": func(context.Context, json.RawMessage) (any, error) {
				return map[string][]string{"sessions": {"work", "play"}}, nil
			},
		},
	})
	defer server.Close()
	var scriptLog bytes.Buffer
	run := func(input string, args ...string) string {
		t.Helper()
		root := NewRoot()
		var out bytes.Buffer
		root.SetIn(strings.NewReader(input))
		root.SetOut(&out)
		scriptLog.Reset()
		root.SetErr(&scriptLog)
		root.SetArgs(append([]string{"-S", server.URL, "do"}, args...))
		if err := root.Execute(); err != nil {
			t.Fatal(err)
		}
		return out.String()
	}
	if out := run("", "-e", `return rex.call("session.list").sessions[rex.args.index]`, "index=2", "--json"); out != "\"play\"\n" {
		t.Fatalf("eval result: %q", out)
	}
	if out := run("", "-e", `
		local encoded = assert(rex.json.encode({a=1,b={"x"}}))
		return string.format("%q / %s", encoded, assert(rex.json.decode(encoded)).b[1])
	`); out != "\"{\\\"a\\\":1,\\\"b\\\":[\\\"x\\\"]}\" / x\n" {
		t.Fatalf("JSON round trip: %q", out)
	}
	if out := run("", "-e", `
		local data = assert(spot.json.decode('{"items":[null,1,null,2],"absent":null}'))
		assert(data.absent == nil and data.items[1] == 1 and data.items[2] == 2)
		assert(rex.json.decode("null") == nil)
		assert(rex.json.encode({}) == "{}")
		assert(rex.json.encode({[3]="x"}) == '{"3":"x"}')
		local cycle = {}; cycle.self = cycle
		local value, err = rex.json.encode(cycle)
		assert(value == nil and type(err) == "string")
		value, err = rex.json.decode("invalid")
		assert(value == nil and type(err) == "string")
		return rex.json.encode({a=1}, {indent=true})
	`); out != "{\n  \"a\": 1\n}\n" {
		t.Fatalf("JSON helpers: %q", out)
	}
	if out := run(`return rex.args.name`, "-", "--args", `{"name":"work"}`); out != "work\n" {
		t.Fatalf("stdin script result: %q", out)
	}
	run("", "-e", `
		local ticks = 0
		local timer, after
		timer = rex.every(.001, function(ctx)
			assert(ctx.origin == "timer" and timer:active())
			ticks = ticks + 1
			if ticks == 4 then
				after = rex.after(0, function(ctx)
					assert(ctx.origin == "timer" and not after:active())
					timer:cancel()
					assert(not timer:active())
					rex.log("after fired, cancelled at " .. ticks)
				end)
			end
			rex.log("tick " .. ticks)
		end)
		assert(timer:active())
		local cancelled = spot.after(30, function() error("cancelled timer ran") end)
		cancelled:cancel()
	`, "--for", "1s")
	if want := "running: 1 timer; Ctrl-C to stop\nINFO: tick 1\nINFO: tick 2\nINFO: tick 3\nINFO: tick 4\nINFO: after fired, cancelled at 4\n"; scriptLog.String() != want {
		t.Fatalf("Lua timers: %q", scriptLog.String())
	}
	for _, timer := range []string{"after", "every"} {
		for _, seconds := range []string{"100ms", "0.1"} {
			run("", "-e", fmt.Sprintf(`
				local ok, err = pcall(rex.%s, %q, function() end)
				assert(not ok and string.find(err, %q, 1, true))
			`, timer, seconds, "rex."+timer+": seconds must be a number, got string"))
		}
	}
	file := "result.lua"
	if err := os.WriteFile(file, []byte(`return {count=2}`), 0600); err != nil {
		t.Fatal(err)
	}
	if out := run("", file, "--json"); out != "{\"count\":2}\n" {
		t.Fatalf("file script result: %q", out)
	}
	var completion bytes.Buffer
	root := NewRoot()
	root.SetOut(&completion)
	root.SetArgs([]string{"__complete", "do", "res"})
	if err := root.Execute(); err != nil || !strings.Contains(completion.String(), "result.lua\tLua script") {
		t.Fatalf("completing Lua script: %q, %v", completion.String(), err)
	}
}

func TestClientListOnOlderServer(t *testing.T) {
	server := httptest.NewServer(control.Control{
		Authorize: func(*http.Request) bool { return true },
		Methods: map[string]control.Method{
			"client.list": func(context.Context, json.RawMessage) (any, error) {
				return nil, errors.New("method_not_found: client.list")
			},
		},
	})
	defer server.Close()
	root := NewRoot()
	root.SetArgs([]string{"-S", server.URL, "client", "ls"})
	err := root.Execute()
	if ExitStatus(err) != 4 || !strings.Contains(err.Error(), "this server is too old for spot client ls; it needs Spot 0.1.0 or later") {
		t.Fatalf("older server: %v (status %d)", err, ExitStatus(err))
	}
}

func TestServerStatusCommand(t *testing.T) {
	srv := httptest.NewServer(control.Control{
		Authorize: func(*http.Request) bool { return true },
		Methods:   map[string]control.Method{"server.status": func(context.Context, json.RawMessage) (any, error) { return map[string]bool{"ready": true}, nil }},
	})
	defer srv.Close()
	var stdout bytes.Buffer
	root := NewRoot()
	root.SetOut(&stdout)
	root.SetArgs([]string{"server", "status", "-S", srv.URL, "--json"})
	if err := root.Execute(); err != nil {
		t.Fatal(err)
	}
	if stdout.String() != "{\"ready\":true}\n" {
		t.Fatal(stdout.String())
	}
	stdout.Reset()
	root = NewRoot()
	root.SetOut(&stdout)
	root.SetArgs([]string{"server", "status", "-S", srv.URL})
	if err := root.Execute(); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(stdout.String(), "endpoint: "+srv.URL) || !strings.Contains(stdout.String(), "sessions: 0") {
		t.Fatalf("unexpected status: %q", stdout.String())
	}
}

func TestMacOSServerStatusJSON(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("macOS status output")
	}
	const payload = `{"config":{},"pairing":{"state":"off"},"terminal_snapshots":false,"device_policy":{"managed":false},"pid":42}`
	var output bytes.Buffer
	if err := renderServerStatusJSON(&output, json.RawMessage(payload)); err != nil {
		t.Fatal(err)
	}
	if got := output.String(); got != "{\"device_policy\":{\"managed\":false},\"pid\":42}\n" {
		t.Fatalf("unexpected status: %s", got)
	}
}

func TestVersionCommand(t *testing.T) {
	for _, asJSON := range []bool{false, true} {
		var output bytes.Buffer
		cmd := NewRoot()
		cmd.SetOut(&output)
		args := []string{"version"}
		if asJSON {
			args = append(args, "--json")
		}
		cmd.SetArgs(args)
		if err := cmd.Execute(); err != nil {
			t.Fatal(err)
		}
		if asJSON {
			var info versionInfo
			if err := json.Unmarshal(output.Bytes(), &info); err != nil || info.Platform == "" || info.Revision != control.PreviewRevision || info.MinRevision != 0 {
				t.Fatalf("unexpected version: %q (%v)", output.String(), err)
			}
		} else if !strings.Contains(output.String(), "api: revision 57 (supports 0 to 57)") {
			t.Fatalf("unexpected version: %q", output.String())
		}
	}
}

func TestWhoamiOverFixture(t *testing.T) {
	t.Setenv("SPOT_SESSION", "session:work")
	t.Setenv("SPOT_BLOCK", "block:editor")
	srv := httptest.NewServer(control.Control{
		Authorize: func(*http.Request) bool { return true },
		Methods: map[string]control.Method{
			"server.whoami": func(context.Context, json.RawMessage) (any, error) {
				return json.RawMessage(`{"principal":{"kind":"peer","transport":"unix","display":"uid 501","uid":501},"account":"devin"}`), nil
			},
			"server.status": func(context.Context, json.RawMessage) (any, error) {
				return json.RawMessage(`{"session_count":1}`), nil
			},
			"session.list_blocks": func(context.Context, json.RawMessage) (any, error) {
				return json.RawMessage(`{"blocks":[{"block_id":"block:editor","window_id":"window:main"}]}`), nil
			},
		},
	})
	defer srv.Close()
	run := func(flags ...string) string {
		t.Helper()
		var out bytes.Buffer
		root := NewRoot()
		root.SetOut(&out)
		root.SetArgs(append([]string{"whoami", "-S", srv.URL}, flags...))
		if err := root.Execute(); err != nil {
			t.Fatal(err)
		}
		return out.String()
	}
	if got := run(); !strings.Contains(got, "uid 501 over unix, acting as devin") || !strings.Contains(got, "window: window:main") {
		t.Fatal(got)
	}
	var report whoamiReport
	if got := run("--json"); json.Unmarshal([]byte(got), &report) != nil || report.Location.Block != "block:editor" || report.Principal.UID == nil || *report.Principal.UID != 501 {
		t.Fatal(got)
	}
}

func TestAPIRequestTimeout(t *testing.T) {
	release := make(chan struct{})
	srv := httptest.NewServer(control.Control{
		Authorize: func(*http.Request) bool { return true },
		Methods: map[string]control.Method{
			"server.status": func(context.Context, json.RawMessage) (any, error) {
				<-release
				return nil, nil
			},
		},
	})
	defer srv.Close()
	defer close(release)

	root := NewRoot()
	root.SetArgs([]string{"server", "status", "-S", srv.URL, "--timeout", "50ms"})
	err := root.Execute()
	if !errors.Is(err, context.DeadlineExceeded) || !strings.Contains(err.Error(), "server.status timed out after 50ms; increase --timeout") {
		t.Fatalf("unexpected timeout: %v", err)
	}
}

func TestAPIOversizedRequest(t *testing.T) {
	srv := httptest.NewServer(control.Control{Authorize: func(*http.Request) bool { return true }})
	defer srv.Close()

	root := NewRoot()
	root.SetIn(strings.NewReader(`{"value":"` + strings.Repeat("x", (1<<20)-len(`{"value":""}`)) + `"}`))
	root.SetArgs([]string{"-S", srv.URL, "api", "call", "server.status", "-"})
	err := root.Execute()
	var oversized *control.RequestTooLargeError
	if !errors.As(err, &oversized) || oversized.Size <= oversized.Limit || !strings.Contains(err.Error(), "the server accepts at most 1024 KiB") {
		t.Fatalf("unexpected request error: %v", err)
	}
}
