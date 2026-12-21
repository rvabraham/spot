package cli

import (
	_ "embed"
	"io"

	"github.com/spf13/cobra"
)

//go:embed xterm-rex.terminfo
var terminfoSource string

func newTerminfoCommand() *cobra.Command {
	cmd := &cobra.Command{Use: "terminfo", RunE: func(cmd *cobra.Command, _ []string) error { return cmd.Help() }}
	cmd.AddCommand(newTerminfoShowCommand(), newTerminfoSetupCommand(), newTerminfoRemoveCommand(), newTerminfoStatusCommand(), newTerminfoHostCommand())
	return cmd
}

func newTerminfoShowCommand() *cobra.Command {
	return &cobra.Command{Use: "show", Args: cobra.NoArgs, RunE: func(cmd *cobra.Command, _ []string) error {
		_, err := io.WriteString(cmd.OutOrStdout(), terminfoSource)
		return err
	}}
}
