package cli

import (
	"encoding/json"

	"github.com/spf13/cobra"
)

func (t *endpoint) newBlockListCommand() *cobra.Command {
	return newPlacementListCommand(&placementListOptions{}, true, t.blockList)
}

func (t *endpoint) blockList(cmd *cobra.Command, opts placementListOptions) error {
	return t.listPlacement(cmd, opts, "block", "session.list_blocks", renderBlockList)
}

func renderBlockList(cmd *cobra.Command, rows []json.RawMessage, sessions []string, short bool) error {
	return renderPlacementList(cmd, "WINDOW\tID\tFLAVOR\tLABEL\tPLACEMENT\tOWNER", rows, sessions, short, func(raw json.RawMessage, short bool) ([]string, error) {
		var row struct {
			Window    string `json:"window_id"`
			ID        string `json:"block_id"`
			Flavor    string `json:"flavor"`
			Label     string `json:"label"`
			Placement string `json:"placement"`
			Owner     string `json:"owner"`
		}
		err := json.Unmarshal(raw, &row)
		return []string{formatListID(row.Window, short), formatListID(row.ID, short), row.Flavor, row.Label, row.Placement, formatShortBlockOwner(row.Owner, short)}, err
	})
}
