package cli

import (
	"encoding/json"

	"github.com/spf13/cobra"
)

func (t *endpoint) newSessionListCommand() *cobra.Command {
	var asJSON, quiet, short bool
	cmd := &cobra.Command{Use: "ls", Aliases: []string{"list"}, Args: cobra.NoArgs, RunE: func(cmd *cobra.Command, _ []string) error {
		return t.listSessions(cmd, asJSON, quiet, short)
	}}
	listFlags(cmd, &asJSON, &quiet, &short)
	return cmd
}

func (t *endpoint) listSessions(cmd *cobra.Command, asJSON, quiet, short bool) error {
	raw, err := t.callAPIMethod(cmd, "", "session.list", nil)
	if err != nil {
		return err
	}
	out := cmd.OutOrStdout()
	if asJSON {
		return renderAPIJSON(out, raw, false)
	}
	var result struct {
		Sessions []listSession `json:"sessions"`
	}
	if err := json.Unmarshal(raw, &result); err != nil {
		return err
	}
	if quiet {
		return renderListQuiet(out, result.Sessions, short, func(session listSession) (string, error) { return session.ID, nil })
	}
	if len(result.Sessions) == 0 {
		return renderEmptyListHint(cmd, "No sessions. Run 'spot new' to create one.")
	}
	return renderListTable(out, "LABEL\tID", result.Sessions, func(_ int, session listSession) ([]string, error) {
		return []string{session.Label, formatListID(session.ID, short)}, nil
	})
}
