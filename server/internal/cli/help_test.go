package cli

import (
	"bytes"
	"context"
	"slices"
	"strings"
	"testing"
)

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
