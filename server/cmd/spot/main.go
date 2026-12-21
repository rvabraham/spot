package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/signal"
	"syscall"

	"github.com/rvabraham/spot/server/internal/cli"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	status := run(ctx, os.Args[0], os.Args[1:], os.Stderr)
	stop()
	if status != 0 {
		os.Exit(status)
	}
}

func run(ctx context.Context, program string, args []string, stderr io.Writer) int {
	app := cli.App{IO: cli.IO{Stderr: stderr}}
	if err := app.Run(ctx, program, args); err != nil {
		var status interface{ ExitStatus() int }
		if !errors.Is(err, context.Canceled) && !errors.As(err, &status) {
			fmt.Fprintln(stderr, err)
		}
		return cli.ExitStatus(err)
	}
	return 0
}
