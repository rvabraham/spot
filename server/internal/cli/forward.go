package cli

import "github.com/spf13/cobra"

func (t *endpoint) newForwardCommand() *cobra.Command {
	cmd := &cobra.Command{Use: "forward", Aliases: []string{"fwd"}, Args: cobra.NoArgs, RunE: func(cmd *cobra.Command, _ []string) error {
		return cmd.Help()
	}}
	cmd.AddCommand(t.newForwardListCommand(), t.newForwardCloseCommand(), t.newForwardOpenCommand(), t.newForwardShareCommand(), t.newForwardNewCommand(), t.newForwardSSHAgentCommand())
	return cmd
}
