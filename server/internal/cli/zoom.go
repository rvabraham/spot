package cli

import (
	"errors"

	"github.com/spf13/cobra"
)

func (t *endpoint) newZoomCommandWithDescription() *cobra.Command {
	var session, window, block string
	var on, off bool
	cmd := &cobra.Command{Use: "zoom [BLOCK]", Args: cobra.MaximumNArgs(1), RunE: func(cmd *cobra.Command, args []string) error {
		return t.zoomBlock(cmd, args, session, window, block, on, off)
	}}
	cmd.Flags().StringVarP(&session, "session", "s", "", "use session")
	cmd.Flags().StringVarP(&window, "window", "w", "", "use window")
	cmd.Flags().StringVarP(&block, "block", "b", "", "select block")
	cmd.Flags().BoolVar(&on, "on", false, "enable zoom")
	cmd.Flags().BoolVar(&off, "off", false, "disable zoom")
	cmd.MarkFlagsMutuallyExclusive("on", "off")
	return cmd
}

func (t *endpoint) zoomBlock(cmd *cobra.Command, args []string, session, window, block string, on, off bool) error {
	if len(args) != 0 {
		if cmd.Flags().Changed("block") {
			return errors.New("pass a block as an argument or with --block, not both")
		}
		block = args[0]
	}
	ids, err := t.listSessionIDs(cmd, session, false)
	if err != nil {
		return err
	}
	lookup := placementLookup{endpoint: t, cmd: cmd, session: ids[0]}
	id, err := lookup.block(block, window)
	if err != nil {
		return err
	}
	payload := map[string]any{"session_id": ids[0], "block_id": id}
	if on || off {
		payload["zoom"] = on
	}
	return t.changePlacement(cmd, "session.zoom_block", payload)
}
