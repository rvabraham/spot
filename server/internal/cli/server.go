package cli

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/spf13/cobra"
)

func (t *endpoint) connectTimeoutError(ctx context.Context, err error) error {
	if interrupted(ctx.Err()) {
		return ctx.Err()
	}
	if errors.Is(ctx.Err(), context.DeadlineExceeded) {
		return t.outlivedTimeout(t.timeout, err)
	}
	return t.serverError(err)
}

func (t *endpoint) outlivedTimeout(limit time.Duration, err error) error {
	return timeoutError("connecting to the server", limit, err)
}

func interrupted(err error) bool { return errors.Is(err, context.Canceled) }

// ? No native endpoint discovery or manager fallback.
func (t *endpoint) serverError(err error) error {
	if t.server == "" {
		return localServerError(err)
	}
	return connectionError(t.server, err)
}

func connectionError(address string, err error) error {
	return fmt.Errorf("connecting to %s: %w", address, err)
}

func (t *endpoint) refuseHostLabel() error {
	if t.server != "" && !strings.ContainsAny(t.server, ":/") {
		return fmt.Errorf("%q is a host label; specify a local Unix endpoint", t.server)
	}
	return nil
}

// ? Only server subcommands implemented by the fixture are registered here.
func (t *endpoint) newServerCommand() *cobra.Command {
	cmd := &cobra.Command{Use: "server [command]", RunE: func(cmd *cobra.Command, _ []string) error {
		return cmd.Help()
	}}
	cmd.AddCommand(newServerRunCommand(), t.newServerStartCommand(), t.newServerStatusCommand(), t.newServerLogsCommand(),
		t.newServerStopCommand(), t.newServerInstallCommand(), t.newServerUninstallCommand(), t.newServerTailscaleCommand(),
		t.newServerDevicePolicyCommand())
	return cmd
}

func socketModeFlag(cmd *cobra.Command, mode *socketMode) {
	cmd.Flags().Var(mode, "socket-mode", "set Unix socket permissions to `MODE`, owner and group bits only")
}

type socketMode os.FileMode

func (m *socketMode) Set(value string) error {
	mode, err := strconv.ParseUint(value, 8, 32)
	if err != nil || mode&^0770 != 0 {
		return fmt.Errorf("invalid socket mode %q (want octal owner and group permission bits such as 0600 or 0660)", value)
	}
	*m = socketMode(mode)
	return nil
}

func (m *socketMode) String() string { return fmt.Sprintf("%04o", *m) }
func (*socketMode) Type() string     { return "mode" }
