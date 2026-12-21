//go:build !windows

package cli

import (
	"runtime"

	"github.com/rvabraham/spot/server/internal/install"
	"github.com/spf13/cobra"
)

func localServerInstall(*cobra.Command, []string, serverInstallOptions) error {
	return &install.UnsupportedError{OS: runtime.GOOS}
}

func localServerUninstall(*cobra.Command, serverInstallOptions) error {
	return &install.UnsupportedError{OS: runtime.GOOS}
}
