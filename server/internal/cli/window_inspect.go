package cli

import (
	"encoding/json"
	"errors"
	"fmt"

	"github.com/spf13/cobra"
)

func (t *endpoint) newWindowInspectCommand() *cobra.Command {
	var asJSON bool
	var session string
	cmd := &cobra.Command{Use: "inspect [WINDOW]", Args: cobra.MaximumNArgs(1), RunE: func(cmd *cobra.Command, args []string) error {
		selector := ""
		if len(args) > 0 {
			selector = args[0]
		}
		ids, err := t.listSessionIDs(cmd, session, false)
		if err != nil {
			return err
		}
		lookup := placementLookup{endpoint: t, cmd: cmd, session: ids[0]}
		target, err := lookup.window(selector)
		if err != nil {
			return err
		}
		raw, err := rawWindow(&lookup, target.ID)
		if err != nil {
			return err
		}
		if asJSON {
			_, err = fmt.Fprintln(cmd.OutOrStdout(), string(raw))
			return err
		}
		return formatWindowInspection(cmd, raw)
	}}
	cmd.Flags().StringVarP(&session, "session", "s", "", "use session")
	cmd.Flags().BoolVar(&asJSON, "json", false, "write JSON")
	return cmd
}

func rawWindow(lookup *placementLookup, id string) (json.RawMessage, error) {
	var data struct {
		Windows []json.RawMessage `json:"windows"`
	}
	if err := lookup.read("session.view", &data); err != nil {
		return nil, err
	}
	for _, raw := range data.Windows {
		var w placementWindow
		if err := json.Unmarshal(raw, &w); err != nil {
			return nil, err
		}
		if w.ID == id {
			return raw, nil
		}
	}
	return nil, errors.New("window not found")
}

func formatWindowInspection(cmd *cobra.Command, raw json.RawMessage) error {
	var w struct {
		placementWindow
		Layers []struct {
			Kind   string           `json:"kind"`
			Blocks []placementBlock `json:"blocks"`
		} `json:"layers"`
	}
	if err := json.Unmarshal(raw, &w); err != nil {
		return err
	}
	out := cmd.OutOrStdout()
	if _, err := fmt.Fprintf(out, "%s\t%s\n", w.ID, w.Label); err != nil {
		return err
	}
	for _, layer := range w.Layers {
		for _, b := range layer.Blocks {
			if _, err := fmt.Fprintf(out, "%s\t%s\t%s\n", layer.Kind, b.ID, b.Label); err != nil {
				return err
			}
		}
	}
	return nil
}
