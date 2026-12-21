package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"path/filepath"
	"strings"

	"github.com/spf13/cobra"
)

func (t *endpoint) newInternalDialStdioCommand() *cobra.Command {
	return &cobra.Command{Use: "dial-stdio", Args: cobra.NoArgs, RunE: func(cmd *cobra.Command, _ []string) error {
		return t.dialStdio(cmd.Context(), cmd.InOrStdin(), cmd.OutOrStdout())
	}}
}

// ? Native server discovery and authentication adapters are not available.
func (t *endpoint) dialStdio(ctx context.Context, in io.Reader, out io.Writer) error {
	socket, ok := strings.CutPrefix(t.server, "unix://")
	if !ok || !filepath.IsAbs(socket) {
		return errors.New("dial-stdio requires an explicit local unix:// socket")
	}
	start, cancel := context.WithTimeout(ctx, t.timeout)
	defer cancel()
	var dialer net.Dialer
	conn, err := dialer.DialContext(start, "unix", socket)
	if err != nil {
		return dialStdioError(err)
	}
	defer conn.Close()
	stop := context.AfterFunc(ctx, func() { _ = conn.Close() })
	defer stop()
	writeErr := make(chan error, 1)
	go func() {
		_, err := io.Copy(conn, in)
		writeErr <- errors.Join(err, conn.(*net.UnixConn).CloseWrite())
	}()
	_, err = io.Copy(out, conn)
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if err != nil {
		return dialStdioError(err)
	}
	select {
	case err = <-writeErr:
		return dialStdioError(err)
	default:
		return nil
	}
}

func dialStdioError(err error) error {
	if err == nil {
		return nil
	}
	return fmt.Errorf("dial-stdio: %w", err)
}
