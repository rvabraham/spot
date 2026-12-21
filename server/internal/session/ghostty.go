package session

import (
	"bytes"
	"context"
	"os/exec"
)

func GhosttyDecoder(python, script, library string) func(context.Context, []byte) error {
	return func(ctx context.Context, snapshot []byte) error {
		cmd := exec.CommandContext(ctx, python, script, library)
		cmd.Stdin = bytes.NewReader(snapshot)
		return cmd.Run()
	}
}
