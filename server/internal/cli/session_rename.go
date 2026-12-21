package cli

import "github.com/spf13/cobra"

func (t *endpoint) newSessionRenameCommand() *cobra.Command {
	return &cobra.Command{Use: "rename [SESSION] LABEL", Args: cobra.RangeArgs(1, 2), RunE: func(cmd *cobra.Command, args []string) error {
		selector := ""
		if len(args) == 2 {
			selector = args[0]
		}
		return t.sessionRename(cmd, selector, args[len(args)-1])
	}}
}

func (t *endpoint) sessionRename(cmd *cobra.Command, selector, label string) error {
	ids, err := t.listSessionIDs(cmd, selector, false)
	if err != nil {
		return err
	}
	return t.changePlacement(cmd, "session.set_label", map[string]any{"session_id": ids[0], "label": label})
}
