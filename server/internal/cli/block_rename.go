package cli

import "github.com/spf13/cobra"

func (t *endpoint) newBlockRenameCommand() *cobra.Command {
	var session, window string
	cmd := &cobra.Command{Use: "rename [BLOCK] LABEL", Args: cobra.RangeArgs(1, 2), RunE: func(cmd *cobra.Command, args []string) error {
		selector := ""
		if len(args) == 2 {
			selector = args[0]
		}
		return t.blockRename(cmd, session, window, selector, args[len(args)-1])
	}}
	cmd.Flags().StringVarP(&session, "session", "s", "", "use session SESSION")
	cmd.Flags().StringVarP(&window, "window", "w", "", "use window WINDOW")
	return cmd
}

func (t *endpoint) blockRename(cmd *cobra.Command, session, window, selector, label string) error {
	ids, err := t.listSessionIDs(cmd, session, false)
	if err != nil {
		return err
	}
	lookup := placementLookup{endpoint: t, cmd: cmd, session: ids[0]}
	block, err := lookup.block(selector, window)
	if err != nil {
		return err
	}
	return t.changePlacement(cmd, "session.set_block_label", map[string]any{"session_id": ids[0], "block_id": block, "label": label})
}
