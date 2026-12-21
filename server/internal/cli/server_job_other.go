//go:build !darwin

package cli

import (
	"context"
	"io"
)

func launchServer(_ context.Context, socket string, opts serverStartOptions, stdin io.Reader) (startedServer, error) {
	return launchDetachedServer(socket, opts, stdin)
}

func unloadServerJob(context.Context, string) error { return nil }
