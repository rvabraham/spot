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
