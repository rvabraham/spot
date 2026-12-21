package cli

import "github.com/spf13/cobra"

func (t *endpoint) newWindowCommand() *cobra.Command {
	cmd := &cobra.Command{Use: "window", RunE: func(cmd *cobra.Command, _ []string) error { return cmd.Help() }}
	cmd.AddCommand(t.newWindowListCommand(),
		t.newWindowFocusCommand(), t.newWindowRenameCommand(),
		t.newWindowCloseCommand(), t.newWindowNewCommand(), t.newWindowMoveCommand(), t.newWindowInspectCommand())
	return cmd
}
