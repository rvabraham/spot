package cli

import "github.com/spf13/cobra"

func (t *endpoint) newWindowRenameCommand() *cobra.Command {
	var session string
	cmd := &cobra.Command{Use: "rename [WINDOW] LABEL", Args: cobra.RangeArgs(1, 2), RunE: func(cmd *cobra.Command, args []string) error {
		selector := ""
		if len(args) == 2 {
			selector = args[0]
		}
		return t.windowRename(cmd, session, selector, args[len(args)-1])
	}}
	cmd.Flags().StringVarP(&session, "session", "s", "", "use session SESSION")
	return cmd
}

func (t *endpoint) windowRename(cmd *cobra.Command, session, selector, label string) error {
	ids, err := t.listSessionIDs(cmd, session, false)
	if err != nil {
		return err
	}
	lookup := placementLookup{endpoint: t, cmd: cmd, session: ids[0]}
	window, err := lookup.window(selector)
	if err != nil {
		return err
	}
	return t.changePlacement(cmd, "session.set_window_label", map[string]any{"session_id": ids[0], "window_id": window.ID, "label": label})
}
