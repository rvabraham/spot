package cli

import (
	"encoding/json"
	"errors"
	"os"
	"slices"

	"github.com/spf13/cobra"
)

func (t *endpoint) newSessionMoveCommand() *cobra.Command {
	var before, after string
	var position int
	cmd := &cobra.Command{Use: "move [SESSION]", Args: cobra.MaximumNArgs(1), RunE: func(cmd *cobra.Command, args []string) error {
		return t.sessionMove(cmd, args, before, after, position)
	}}
	cmd.Flags().StringVar(&before, "before", "", "place before session")
	cmd.Flags().StringVar(&after, "after", "", "place after session")
	cmd.Flags().IntVar(&position, "index", 0, "move to one-based position")
	cmd.MarkFlagsOneRequired("before", "after", "index")
	cmd.MarkFlagsMutuallyExclusive("before", "after", "index")
	return cmd
}

func (t *endpoint) sessionMove(cmd *cobra.Command, args []string, before, after string, position int) error {
	// ? The fixture resolves session order from session.list.
	raw, err := t.callAPIMethod(cmd, "", "session.list", nil)
	if err != nil {
		return err
	}
	var data struct {
		Sessions []listSession `json:"sessions"`
	}
	if err := json.Unmarshal(raw, &data); err != nil {
		return err
	}
	resolve := func(selector string) (listSession, error) {
		return matchPlacement(data.Sessions, selector, func(s listSession) (string, string) { return s.ID, s.Label })
	}
	selector := os.Getenv("SPOT_SESSION")
	if len(args) == 1 {
		selector = args[0]
	}
	if selector == "" && len(data.Sessions) == 1 {
		selector = data.Sessions[0].ID
	}
	target, err := resolve(selector)
	if err != nil {
		return err
	}
	remaining := slices.DeleteFunc(slices.Clone(data.Sessions), func(s listSession) bool { return s.ID == target.ID })
	to := len(remaining)
	switch {
	case cmd.Flags().Changed("index"):
		if position < 1 {
			return errors.New("--index must be positive")
		}
		to = min(position-1, to)
	default:
		relative := before
		if cmd.Flags().Changed("after") {
			relative = after
		}
		anchor, err := resolve(relative)
		if err != nil {
			return err
		}
		if target.ID == anchor.ID {
			return nil
		}
		to = slices.IndexFunc(remaining, func(s listSession) bool { return s.ID == anchor.ID })
		if cmd.Flags().Changed("after") {
			to++
		}
	}
	input := map[string]any{"session_id": target.ID}
	if to < len(remaining) {
		input["before_session_id"] = remaining[to].ID
	}
	return tooOldError(t.changePlacement(cmd, "session.move", input), cmd.CommandPath(), "session.move")
}
