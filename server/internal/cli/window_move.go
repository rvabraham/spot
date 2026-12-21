package cli

import (
	"errors"
	"slices"

	"github.com/spf13/cobra"
)

func (t *endpoint) newWindowMoveCommand() *cobra.Command {
	var session, before, after, destination string
	var index int
	var focus bool
	cmd := &cobra.Command{Use: "move [WINDOW]", Args: cobra.MaximumNArgs(1), RunE: func(cmd *cobra.Command, args []string) error {
		return t.windowMove(cmd, args, session, before, after, destination, index, focus)
	}}
	cmd.Flags().StringVarP(&session, "session", "s", "", "use session")
	cmd.Flags().StringVar(&before, "before", "", "place before window")
	cmd.Flags().StringVar(&after, "after", "", "place after window")
	cmd.Flags().IntVar(&index, "index", 0, "move to one-based position")
	cmd.Flags().StringVar(&destination, "to", "", "move to another session")
	cmd.Flags().BoolVar(&focus, "focus", false, "make window active in the destination")
	cmd.MarkFlagsOneRequired("before", "after", "index", "to")
	cmd.MarkFlagsMutuallyExclusive("before", "after", "index")
	return cmd
}

func (t *endpoint) windowMove(cmd *cobra.Command, args []string, session, before, after, destination string, index int, focus bool) error {
	// ? The fixture reorders windows through session RPCs rather than the native control client.
	if focus && destination == "" {
		return errors.New("--focus requires --to")
	}
	if cmd.Flags().Changed("to") && destination == "" {
		return errors.New("--to requires a session")
	}
	ids, err := t.listSessionIDs(cmd, session, false)
	if err != nil {
		return err
	}
	source := placementLookup{endpoint: t, cmd: cmd, session: ids[0]}
	selector := ""
	if len(args) > 0 {
		selector = args[0]
	}
	window, err := source.window(selector)
	if err != nil {
		return err
	}
	params := map[string]any{"session_id": source.session, "window_id": window.ID}
	method := "session.move_window"
	target := &source
	if destination != "" {
		destIDs, err := t.listSessionIDs(cmd, destination, false)
		if err != nil {
			return err
		}
		if destIDs[0] == source.session {
			return errors.New("--to must identify a different session")
		}
		method = "session.transfer_window"
		target = &placementLookup{endpoint: t, cmd: cmd, session: destIDs[0]}
		params["to_session_id"], params["focus"] = target.session, focus
	}
	if err := target.loadWindows(); err != nil {
		return err
	}
	remaining := slices.DeleteFunc(slices.Clone(target.view.Windows), func(w placementWindow) bool { return w.ID == window.ID })
	pos := len(remaining)
	switch {
	case cmd.Flags().Changed("index"):
		if index < 1 {
			return errors.New("--index must be positive")
		}
		pos = min(index-1, pos)
	case cmd.Flags().Changed("before") || cmd.Flags().Changed("after"):
		relative := before
		if cmd.Flags().Changed("after") {
			relative = after
		}
		if relative == "" {
			return errors.New("relative window is required")
		}
		anchor, err := target.window(relative)
		if err != nil {
			return err
		}
		if anchor.ID == window.ID {
			return nil
		}
		pos = slices.IndexFunc(remaining, func(w placementWindow) bool { return w.ID == anchor.ID })
		if cmd.Flags().Changed("after") {
			pos++
		}
	}
	if pos < len(remaining) {
		params["before_window_id"] = remaining[pos].ID
	}
	return t.changePlacement(cmd, method, params)
}
