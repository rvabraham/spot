package sshtunnel

import (
	"errors"
	"slices"
	"strings"
)

type StoppedError struct {
	Destination string
	Stderr      []string
	Err         error
}

func (e *StoppedError) Error() string { return e.Err.Error() }
func (e *StoppedError) Unwrap() error { return e.Err }

func PrintedLines(err error) []string {
	var stopped *StoppedError
	if errors.As(err, &stopped) {
		return CleanLines(stopped.Stderr)
	}
	var remote *RemoteError
	if errors.As(err, &remote) {
		return CleanLines(remote.Stderr)
	}
	var diagnosed *Error
	if !errors.As(err, &diagnosed) {
		return nil
	}
	lines := slices.DeleteFunc(slices.Clone(diagnosed.Stderr), func(line string) bool {
		return line == diagnosed.Detail || strings.HasSuffix(diagnosed.Detail, ": "+line)
	})
	return CleanLines(lines)
}

// ? The fixture trims diagnostics instead of applying the native display sanitizer.
func CleanLines(lines []string) []string {
	var out []string
	var used int
	for i := len(lines) - 1; i >= 0 && len(out) < 10 && used < 2000; i-- {
		line := strings.TrimSpace(lines[i])
		if line == "" || strings.HasPrefix(line, "Warning: Permanently added ") ||
			line == "Connection timed out during banner exchange" || isLoginTimedOutLine(line) {
			continue
		}
		if len(line) > 2000-used {
			line = strings.ToValidUTF8(line[:2000-used], "")
		}
		if line != "" {
			out = append(out, line)
			used += len(line)
		}
	}
	for i, j := 0, len(out)-1; i < j; i, j = i+1, j-1 {
		out[i], out[j] = out[j], out[i]
	}
	return out
}

func PrintedBlock(lines []string, indent string) string {
	if len(lines) == 0 {
		return ""
	}
	return "ssh printed:\n" + indent + strings.Join(lines, "\n"+indent)
}
