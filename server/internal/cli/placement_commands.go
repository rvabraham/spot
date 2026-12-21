package cli

import (
	"encoding/json"
	"fmt"

	"github.com/spf13/cobra"
)

func (t *endpoint) newBlockNewCommand() *cobra.Command {
	var session string
	cmd := &cobra.Command{Use: "new FLAVOR", Args: cobra.ExactArgs(1), RunE: func(cmd *cobra.Command, args []string) error {
		ids, err := t.listSessionIDs(cmd, session, false)
		if err != nil {
			return err
		}
		payload, err := json.Marshal(map[string]string{"session_id": ids[0], "flavor": args[0]})
		if err != nil {
			return err
		}
		raw, err := t.callAPIMethod(cmd, ids[0], "session.new_block", payload)
		if err != nil {
			return err
		}
		var result struct {
			ID string `json:"block_id"`
		}
		if err = json.Unmarshal(raw, &result); err != nil {
			return err
		}
		_, err = fmt.Fprintln(cmd.OutOrStdout(), result.ID)
		return err
	}}
	cmd.Flags().StringVarP(&session, "session", "s", "", "use session SESSION")
	return cmd
}
