package main

import (
	"bytes"
	"context"
	"strings"
	"testing"
)

func TestRunReportsCommandError(t *testing.T) {
	var stderr bytes.Buffer
	status := run(context.Background(), "spot", []string{"--no-such-flag"}, &stderr)
	if status != 1 || !strings.Contains(stderr.String(), "unknown flag: --no-such-flag") {
		t.Fatalf("status %d, stderr %q", status, stderr.String())
	}
}
