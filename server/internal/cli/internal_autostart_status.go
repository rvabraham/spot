package cli

import (
	"encoding/json"
	"fmt"

	"github.com/spf13/cobra"
)

func (t *endpoint) newInternalAutostartStatusCommand() *cobra.Command {
	var asJSON bool
	cmd := &cobra.Command{Use: "autostart-status", Args: cobra.NoArgs, RunE: func(cmd *cobra.Command, _ []string) error {
		if t.autostartWarning != "" {
			if _, err := fmt.Fprintln(cmd.ErrOrStderr(), t.autostartWarning); err != nil {
				return err
			}
		}
		enabled := t.autostart()
		if asJSON {
			return json.NewEncoder(cmd.OutOrStdout()).Encode(map[string]bool{"autostart": enabled})
		}
		_, err := fmt.Fprintln(cmd.OutOrStdout(), enabled)
		return err
	}}
	cmd.Flags().BoolVar(&asJSON, "json", false, "write JSON")
	return cmd
}
