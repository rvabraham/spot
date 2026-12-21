package cli

import (
	"bytes"
	"context"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/rvabraham/spot/server/internal/server"
)

func TestPairingApprovalPrompt(t *testing.T) {
	request := server.ServerPairingRequest{Name: "workspace", Code: "123 456"}
	want := "\n\"workspace\" asks to pair. It shows the code 123 456.\nAllow it only if your device shows the same code. Allow? [y/N] "
	if got := pairingApprovalPrompt(request); got != want {
		t.Fatalf("got %q, want %q", got, want)
	}
}

func TestPairingFollowup(t *testing.T) {
	var out bytes.Buffer
	const invocation = "spot -S unix:///tmp/server.sock"
	const want = "See paired devices with 'spot -S unix:///tmp/server.sock pair list', and unpair one with 'spot -S unix:///tmp/server.sock pair remove DEVICE'.\n"
	if err := writePairingFollowup(&out, invocation); err != nil || out.String() != want {
		t.Fatalf("follow-up: %q (%v)", out.String(), err)
	}
}

func TestInteractivePairInvite(t *testing.T) {
	var out bytes.Buffer
	invite := server.ServerPairingOpenOutput{
		Link:    "rex://pair?a=example",
		Pairing: server.ServerPairingStatus{OpenUntil: time.Date(2026, 1, 1, 15, 4, 0, 0, time.Local)},
	}
	const want = "Scan this code with Spot on the other device:\n\n<qr>\n\nOr run this there:\n\n  spot pair 'rex://pair?a=example'\n\nThe link pairs one device, and works until 15:04.\nWaiting for a device to ask. Press Ctrl-C to stop.\n"
	if err := writeInteractivePairInvite(&out, "<qr>\n", invite); err != nil || out.String() != want {
		t.Fatalf("invite: %q (%v)", out.String(), err)
	}
}

func TestPairingInterrupted(t *testing.T) {
	var out bytes.Buffer
	err := writePairingInterrupted(&out)
	if ExitStatus(err) != 130 || err.Error() != "interrupted" || out.String() != "\nStopped. The link no longer works.\n" {
		t.Fatalf("interruption: %q (%v)", out.String(), err)
	}
}

func TestNetworkingGlobalFlags(t *testing.T) {
	for _, tc := range []struct {
		mode string
		want string
	}{
		{"always", "\x1b[1mUsage:\x1b[0m"},
		{"never", "\nUsage:\n"},
	} {
		var stdout bytes.Buffer
		app := App{IO: IO{Stdout: &stdout}}
		err := app.Run(t.Context(), "spot", []string{"-vv", "--color", tc.mode, "pair", "--help"})
		if err != nil || !strings.Contains(stdout.String(), tc.want) {
			t.Fatalf("%s: %v, stdout %q", tc.mode, err, stdout.String())
		}
		for _, line := range []string{
			"With --no-wait or --json, or when standard input is not a terminal, spot pair",
			"prints the link and exits, and the link keeps working. Answer the device with",
			"asks the server to pair, where LINK is the link received from spot pair",
		} {
			if !strings.Contains(stdout.String(), line+" \n") {
				t.Errorf("%s: missing trailing space on %q", tc.mode, line)
			}
		}
	}
}

func TestPairingActionDevice(t *testing.T) {
	status := server.ServerPairingStatus{
		Request: server.ServerPairingRequest{DeviceID: "pending", Name: "workspace", Code: "123 456"},
		Devices: []server.ServerPairingDevice{{ID: "abc1", Name: "studio"}, {ID: "abc2", Name: "laptop"}},
	}
	for _, tc := range []struct{ action, selector, want string }{
		{"confirm", "123456", "pending"},
		{"reject", "123 456", "pending"},
		{"confirm", "123 457", ""},
		{"remove", "studio", "abc1"},
		{"remove", "abc", ""},
	} {
		if got := pairingActionDevice(status, tc.action, tc.selector).ID; got != tc.want {
			t.Errorf("%s %q: got %q, want %q", tc.action, tc.selector, got, tc.want)
		}
	}
}

func TestNetworkCommandDiagnostics(t *testing.T) {
	for _, tc := range []struct {
		args []string
		want string
	}{
		{[]string{"server", "tailscale", "--json"}, "Error: unknown flag: --json\n\nUsage:\n  spot server tailscale [command] [flags]\n\nRun \"spot server tailscale --help\" for more information.\n"},
		{[]string{"pair", "https://example.invalid"}, "Error: unknown command \"https://example.invalid\" for \"spot pair\"\n\nUsage:\n  spot pair [LINK] [flags]\n\nRun \"spot pair --help\" for more information.\n"},
	} {
		var stderr bytes.Buffer
		app := App{IO: IO{Stderr: &stderr}}
		err := app.Run(context.Background(), "spot", tc.args)
		if ExitStatus(err) != 2 || stderr.String() != tc.want {
			t.Fatalf("%v: exit %d, stderr %q; want exit 2, stderr %q", tc.args, ExitStatus(err), stderr.String(), tc.want)
		}
	}
}

func TestCommandHelp(t *testing.T) {
	for _, tc := range []struct {
		args []string
		want []string
	}{
		{[]string{"--help"}, []string{"Common commands:", "  new ", "  ls, list ", "Layout:", "Resources:", "Automation:", "Server:", "Other:", "  help ", "  version ", "Options:"}},
		{[]string{"server", "install", "--help"}, []string{"Usage:", "spot server install", "Options:", "--package", "Global options:", "--client"}},
	} {
		cmd := NewRoot()
		var out bytes.Buffer
		cmd.SetOut(&out)
		cmd.SetArgs(tc.args)
		if err := cmd.Execute(); err != nil {
			t.Fatal(err)
		}
		result := out.String()
		positions := make([]int, 0, len(tc.want))
		for _, want := range tc.want {
			i := strings.Index(result, want)
			if i < 0 {
				t.Fatalf("%v: missing %q in:\n%s", tc.args, want, result)
			}
			positions = append(positions, i)
		}
		if !slices.IsSorted(positions) {
			t.Fatalf("%v: unexpected help order:\n%s", tc.args, result)
		}
	}
}

func TestGlobalHelpFlags(t *testing.T) {
	t.Setenv("NO_COLOR", "1")
	for _, tc := range []struct {
		args    []string
		colored bool
	}{
		{[]string{"-vv", "version", "--help"}, false},
		{[]string{"open", "--verbose=2", "--color=always", "--help"}, true},
		{[]string{"--color=never", "--help"}, false},
	} {
		cmd := NewRoot()
		var out bytes.Buffer
		cmd.SetOut(&out)
		cmd.SetArgs(tc.args)
		if err := cmd.Execute(); err != nil {
			t.Fatal(err)
		}
		got := out.String()
		if strings.Contains(got, "\x1b[1mUsage:\x1b[0m") != tc.colored ||
			!strings.Contains(got, "--color") || !strings.Contains(got, "-v, --verbose") {
			t.Fatalf("%v: %s", tc.args, got)
		}
	}
	cmd := NewRoot()
	cmd.SetArgs([]string{"--color=unknown", "version"})
	if err := cmd.Execute(); err == nil || !strings.Contains(err.Error(), "invalid color mode") {
		t.Fatalf("invalid color: %v", err)
	}
}
