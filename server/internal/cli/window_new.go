package cli

import "github.com/spf13/cobra"

func (t *endpoint) newWindowNewCommand() *cobra.Command {
	var options terminalOptions
	var session string
	var focus, asJSON bool
	cmd := &cobra.Command{
		Use:  "new [LABEL] [-- COMMAND...]",
		Args: validateNewArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			positional, command := splitNewArgs(cmd, args)
			return t.newTerminalWindow(cmd, options, session, positional, command, focus, asJSON)
		},
	}
	terminalFlags(cmd, &options)
	cmd.Flags().StringVarP(&session, "session", "s", "", "use session")
	cmd.Flags().BoolVar(&focus, "focus", true, "make the new window active")
	cmd.Flags().BoolVar(&asJSON, "json", false, "write JSON")
	return cmd
}

func (t *endpoint) newTerminalWindow(cmd *cobra.Command, options terminalOptions, session string, positional, command []string, focus, asJSON bool) error {
	// ? The fixture creates a layout but does not wait for the terminal child.
	node, err := t.terminalBlockInput(cmd, options, command, "")
	if err != nil {
		return err
	}
	ids, err := t.listSessionIDs(cmd, session, false)
	if err != nil {
		return err
	}
	payload := map[string]any{"session_id": ids[0], "layout": node, "focus": focus}
	if len(positional) != 0 {
		payload["window_label"] = positional[0]
	}
	return hostCreationError(options.host, t.writeCreation(cmd, "session.new_window", payload, "window_id", asJSON))
}
