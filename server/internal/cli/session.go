package cli

import "github.com/spf13/cobra"

func (t *endpoint) newSessionCommand() *cobra.Command {
	cmd := &cobra.Command{Use: "session", RunE: func(cmd *cobra.Command, _ []string) error { return cmd.Help() }}
	cmd.AddCommand(t.newSessionListCommand(), t.newSessionRenameCommand(), t.newSessionCreateCommand(), t.newSessionKillCommand(), t.newSessionMoveCommand(), t.newSessionInspectCommand())
	return cmd
}
