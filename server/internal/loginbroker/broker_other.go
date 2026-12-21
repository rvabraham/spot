//go:build !linux

package loginbroker

import (
	"context"
	"errors"
	"log/slog"
)

func Run(context.Context, Options, *slog.Logger) error {
	return errors.New("login-server requires Linux with systemd")
}
