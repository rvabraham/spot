package cli

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/spf13/cobra"
)

func (a *App) resolveAutostart(cmd *cobra.Command, t *endpoint) {
	if cmd.Flags().Changed("autostart") {
		return
	}
	value := strings.TrimSpace(a.WorldEnv.Getenv("SPOT_AUTOSTART"))
	if value == "" {
		return
	}
	enabled, err := strconv.ParseBool(value)
	if err != nil {
		t.autostartWarning = "ignoring invalid SPOT_AUTOSTART: expected a boolean"
		return
	}
	t.autostartEnabled = enabled
}

func (t *endpoint) autostart() bool { return t.autostartEnabled }

func (t *endpoint) autostartError(err error) error {
	if !t.autostart() {
		return refusedAutostartError(err)
	}
	return fmt.Errorf("could not start the local server: %w", err)
}

func refusedAutostartError(err error) error {
	return &rewordedError{err: err, message: "local server is not running; autostart is disabled"}
}

func systemdUnitFor(endpoint, platform string) string {
	if platform == "linux" {
		switch endpoint {
		case "unix:///run/spot/server.sock":
			return "spot.service"
		case "unix:///run/spot/login-server.sock":
			return "spot-login-server.service"
		}
	}
	return ""
}

type rewordedError struct {
	err     error
	message string
}

func (e *rewordedError) Error() string { return e.message }
func (e *rewordedError) Unwrap() error { return e.err }
