package cli

import (
	"encoding/json"
	"fmt"
	"text/tabwriter"

	"github.com/spf13/cobra"
)

func (t *endpoint) newBlockTypesCommand() *cobra.Command {
	var asJSON bool
	cmd := &cobra.Command{Use: "types", Args: cobra.NoArgs, RunE: func(cmd *cobra.Command, _ []string) error {
		raw, err := t.callAPIMethod(cmd, "", "block_creator.list", nil)
		if err != nil {
			return err
		}
		out := cmd.OutOrStdout()
		if asJSON {
			return renderRawJSON(out, raw)
		}
		var result struct {
			Creators []struct {
				Flavors []struct {
					Flavor      string `json:"flavor"`
					Title       string `json:"title"`
					Description string `json:"description"`
				} `json:"flavors"`
			} `json:"creators"`
		}
		if err := json.Unmarshal(raw, &result); err != nil {
			return err
		}
		w := tabwriter.NewWriter(out, 0, 4, 2, ' ', 0)
		started := false
		for _, creator := range result.Creators {
			for _, f := range creator.Flavors {
				if !started {
					if _, err := fmt.Fprintln(w, "FLAVOR\tTITLE\tDESCRIPTION"); err != nil {
						return err
					}
					started = true
				}
				if _, err := fmt.Fprintf(w, "%s\t%s\t%s\n", f.Flavor, f.Title, f.Description); err != nil {
					return err
				}
			}
		}
		return w.Flush()
	}}
	cmd.Flags().BoolVar(&asJSON, "json", false, "output block types as JSON")
	return cmd
}
