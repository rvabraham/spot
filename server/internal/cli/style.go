package cli

import (
	"fmt"
	"io"
)

type ColorMode string

func (m *ColorMode) Set(value string) error {
	switch ColorMode(value) {
	case "auto", "always", "never":
		*m = ColorMode(value)
		return nil
	default:
		return fmt.Errorf("invalid color mode %q (want auto, always, or never)", value)
	}
}

func (m *ColorMode) String() string {
	if m == nil || *m == "" {
		return "auto"
	}
	return string(*m)
}

func (*ColorMode) Type() string { return "mode" }

type colorEnvironment interface {
	Getenv(string) string
	IsTerminal(io.Writer) bool
}

func colorEnabled(mode ColorMode, env colorEnvironment, output io.Writer) bool {
	switch mode {
	case "never":
		return false
	case "always":
		return true
	}
	return env.Getenv("NO_COLOR") == "" && env.IsTerminal(output)
}
