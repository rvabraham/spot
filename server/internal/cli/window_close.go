package cli

import "github.com/spf13/cobra"

func (t *endpoint) newWindowCloseCommand() *cobra.Command {
	var sessionSelector string
	cmd := &cobra.Command{Use: "close WINDOW...", Args: cobra.MinimumNArgs(1), RunE: func(cmd *cobra.Command, args []string) error {
		return t.windowClose(cmd, sessionSelector, args)
	}}
	cmd.Flags().StringVarP(&sessionSelector, "session", "s", "", "use session")
	return cmd
}

func (t *endpoint) windowClose(cmd *cobra.Command, sessionSelector string, args []string) error {
	ids, err := t.listSessionIDs(cmd, sessionSelector, false)
	if err != nil {
		return err
	}
	lookup := placementLookup{endpoint: t, cmd: cmd, session: ids[0]}
	windows := make([]string, 0, len(args))
	seen := make(map[string]bool, len(args))
	for _, arg := range args {
		window, err := lookup.window(arg)
		if err != nil {
			return err
		}
		if !seen[window.ID] {
			seen[window.ID] = true
			windows = append(windows, window.ID)
		}
	}
	return t.closeWindows(cmd, ids[0], windows)
}

func (t *endpoint) closeWindows(cmd *cobra.Command, session string, windows []string) error {
	for _, id := range windows {
		if err := t.changePlacement(cmd, "session.close_window", map[string]any{"session_id": session, "window_id": id}); err != nil {
			return err
		}
	}
	return nil
}
