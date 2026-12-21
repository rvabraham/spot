package cli

import (
	"encoding/json"

	"github.com/spf13/cobra"
)

func (t *endpoint) newSessionKillCommand() *cobra.Command {
	return &cobra.Command{Use: "kill SESSION...", Args: cobra.MinimumNArgs(1), RunE: func(cmd *cobra.Command, args []string) error {
		return t.sessionKill(cmd, args)
	}}
}

func (t *endpoint) sessionKill(cmd *cobra.Command, args []string) error {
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
	ids := make([]string, 0, len(args))
	seen := make(map[string]bool, len(args))
	for _, arg := range args {
		target, err := matchPlacement(data.Sessions, arg, func(s listSession) (string, string) { return s.ID, s.Label })
		if err != nil {
			return err
		}
		if !seen[target.ID] {
			seen[target.ID] = true
			ids = append(ids, target.ID)
		}
	}
	return destroySessions(t, cmd, ids)
}

// ? The fixture calls the server separately for each selected session.
func destroySessions(t *endpoint, cmd *cobra.Command, ids []string) error {
	for _, id := range ids {
		if err := t.changePlacement(cmd, "session.destroy", map[string]any{"session_id": id}); err != nil {
			return err
		}
	}
	return nil
}
