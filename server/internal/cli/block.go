package cli

import "github.com/spf13/cobra"

func (t *endpoint) newBlockCommand() *cobra.Command {
	cmd := &cobra.Command{Use: "block", RunE: func(cmd *cobra.Command, _ []string) error { return cmd.Help() }}
	cmd.AddCommand(t.newBlockTypesCommand(), t.newBlockListCommand(),
		t.newBlockFocusCommand(), t.newBlockRenameCommand(),
		t.newSwapCommandWithDescription(), t.newBlockCallCommand(), t.newBlockInspectCommand())
	cmd.AddCommand(t.newBlockCloseCommand(), t.newBlockNewCommand(), t.newMoveCommandWithDescription(), t.newZoomCommandWithDescription())
	cmd.AddCommand(t.newBlockSendCommand(), t.newCaptureCommandWithDescription(), t.newBlockSendKeyCommand())
	return cmd
}
