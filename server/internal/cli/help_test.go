package cli

import (
	"bytes"
	"slices"
	"strings"
	"testing"
)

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
