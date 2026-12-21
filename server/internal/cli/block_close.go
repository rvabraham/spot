package cli

import (
	"slices"

	"github.com/spf13/cobra"
)

func (t *endpoint) newBlockCloseCommand() *cobra.Command {
	var session, window string
	cmd := &cobra.Command{Use: "close BLOCK...", Args: cobra.MinimumNArgs(1), RunE: func(cmd *cobra.Command, args []string) error {
		return t.blockClose(cmd, session, window, args)
	}}
	cmd.Flags().StringVarP(&session, "session", "s", "", "use session SESSION")
	cmd.Flags().StringVarP(&window, "window", "w", "", "use window WINDOW")
	return cmd
}

func (t *endpoint) blockClose(cmd *cobra.Command, session, window string, args []string) error {
	ids, err := t.listSessionIDs(cmd, session, false)
	if err != nil {
		return err
	}
	lookup := placementLookup{endpoint: t, cmd: cmd, session: ids[0]}
	var blocks []string
	for _, selector := range args {
		id, err := lookup.block(selector, window)
		if err != nil {
			return err
		}
		if !slices.Contains(blocks, id) {
			blocks = append(blocks, id)
		}
	}
	return t.closeBlocks(cmd, ids[0], blocks)
}

func (t *endpoint) closeBlocks(cmd *cobra.Command, session string, blocks []string) error {
	for _, id := range blocks {
		if err := t.changePlacement(cmd, "block.close", map[string]any{"session_id": session, "block_id": id}); err != nil {
			return err
		}
	}
	return nil
}
