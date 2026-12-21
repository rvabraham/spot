package cli

import "github.com/spf13/cobra"

func (t *endpoint) newSwapCommandWithDescription() *cobra.Command {
	var session, window string
	cmd := &cobra.Command{Use: "swap BLOCK OTHER", Args: cobra.ExactArgs(2), RunE: func(cmd *cobra.Command, args []string) error {
		return t.swapBlocks(cmd, session, window, args[0], args[1])
	}}
	cmd.Flags().StringVarP(&session, "session", "s", "", "use session SESSION")
	cmd.Flags().StringVarP(&window, "window", "w", "", "use window WINDOW")
	return cmd
}

func (t *endpoint) swapBlocks(cmd *cobra.Command, session, window, first, second string) error {
	ids, err := t.listSessionIDs(cmd, session, false)
	if err != nil {
		return err
	}
	lookup := placementLookup{endpoint: t, cmd: cmd, session: ids[0]}
	block, err := lookup.block(first, window)
	if err != nil {
		return err
	}
	other, err := lookup.block(second, window)
	if err != nil {
		return err
	}
	return t.changePlacement(cmd, "session.swap_blocks", map[string]any{"session_id": ids[0], "block_id": block, "other_block_id": other})
}
