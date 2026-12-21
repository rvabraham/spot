package cli

import (
	"errors"
	"fmt"
	"slices"

	"github.com/spf13/cobra"
)

func (t *endpoint) newMoveCommandWithDescription() *cobra.Command {
	var session, window string
	var ratio float64
	cmd := &cobra.Command{Use: "move [BLOCK] DIRECTION ANCHOR", Args: validateMoveArgs, RunE: func(cmd *cobra.Command, args []string) error {
		return t.moveBlock(cmd, args, session, window, ratio)
	}}
	cmd.Flags().StringVarP(&session, "session", "s", "", "use session SESSION")
	cmd.Flags().StringVarP(&window, "window", "w", "", "use window WINDOW")
	cmd.Flags().Float64Var(&ratio, "ratio", 50, "percentage of split assigned to the moved block")
	return cmd
}

func (t *endpoint) moveBlock(cmd *cobra.Command, args []string, session, window string, ratio float64) error {
	// ? The fixture resolves placement with separate lookups instead of one attached control client.
	axis, side, split, err := parseSplitPlacement(args[len(args)-2], ratio)
	if err != nil {
		return err
	}
	ids, err := t.listSessionIDs(cmd, session, false)
	if err != nil {
		return err
	}
	l := placementLookup{endpoint: t, cmd: cmd, session: ids[0]}
	var selector string
	if len(args) == 3 {
		selector = args[0]
	}
	id, err := l.block(selector, window)
	if err != nil {
		return err
	}
	anchor, err := l.block(args[len(args)-1], "")
	if err != nil {
		return err
	}
	blocks, err := l.blockList()
	if err != nil {
		return err
	}
	if !slices.ContainsFunc(blocks, func(b placementBlock) bool { return b.ID == id && b.WindowID != "" }) {
		return errors.New("move requires a placed block")
	}
	return t.changePlacement(cmd, "session.move_block", map[string]any{"session_id": ids[0], "block_id": id, "anchor_block_id": anchor, "direction": axis, "side": side, "ratio": split})
}

func validateMoveArgs(_ *cobra.Command, args []string) error {
	if len(args) != 2 && len(args) != 3 {
		return errors.New("requires DIRECTION and ANCHOR, with an optional BLOCK")
	}
	if _, _, _, err := parseSplitPlacement(args[len(args)-2], 50); err != nil {
		return fmt.Errorf("second-to-last argument must be a direction word: %w", err)
	}
	return nil
}
