package cli

import (
	"encoding/json"
	"fmt"
	"maps"
	"slices"

	"github.com/spf13/cobra"
)

func (t *endpoint) newBlockInspectCommand() *cobra.Command {
	var sessionSelector, windowSelector string
	var asJSON bool
	cmd := &cobra.Command{Use: "inspect [BLOCK]", Args: cobra.MaximumNArgs(1), RunE: func(cmd *cobra.Command, args []string) error {
		ids, err := t.listSessionIDs(cmd, sessionSelector, false)
		if err != nil {
			return err
		}
		lookup := placementLookup{endpoint: t, cmd: cmd, session: ids[0]}
		selector := ""
		if len(args) == 1 {
			selector = args[0]
		}
		id, err := lookup.block(selector, windowSelector)
		if err != nil {
			return err
		}
		payload, err := json.Marshal(map[string]string{"session_id": ids[0], "block_id": id})
		if err != nil {
			return err
		}
		raw, err := t.callAPIMethod(cmd, "", "session.describe_block", payload)
		if err != nil {
			return err
		}
		if asJSON {
			_, err = fmt.Fprintln(cmd.OutOrStdout(), string(raw))
			return err
		}
		return formatBlockInspection(cmd, raw)
	}}
	cmd.Flags().StringVarP(&sessionSelector, "session", "s", "", "use session")
	cmd.Flags().StringVarP(&windowSelector, "window", "w", "", "use window")
	cmd.Flags().BoolVar(&asJSON, "json", false, "write JSON")
	return cmd
}

func formatBlockInspection(cmd *cobra.Command, raw json.RawMessage) error {
	var description struct {
		Block placementBlock `json:"block"`
		API   struct {
			Methods map[string]struct {
				Description string `json:"description"`
			} `json:"methods"`
		} `json:"api"`
	}
	if err := json.Unmarshal(raw, &description); err != nil {
		return err
	}
	out := cmd.OutOrStdout()
	if _, err := fmt.Fprintf(out, "%s\t%s\t%s\n", description.Block.ID, description.Block.Label, description.Block.Creator); err != nil {
		return err
	}
	for _, name := range slices.Sorted(maps.Keys(description.API.Methods)) {
		if _, err := fmt.Fprintf(out, "%s\t%s\n", name, description.API.Methods[name].Description); err != nil {
			return err
		}
	}
	return nil
}
