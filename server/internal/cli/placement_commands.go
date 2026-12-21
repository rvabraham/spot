package cli

import (
	"encoding/json"
	"errors"
	"fmt"

	control "github.com/rvabraham/spot/server/internal/server/http"
	"github.com/spf13/cobra"
)

func (t *endpoint) newBlockNewCommand() *cobra.Command {
	var session, window, block, label, direction, host string
	var ratio float64
	var focus, asJSON bool
	cmd := &cobra.Command{Use: "new [flags] FLAVOR [OPTIONS]", Args: cobra.RangeArgs(1, 2), RunE: func(cmd *cobra.Command, args []string) error {
		options, err := readCallArgs(cmd, args[1:])
		if err != nil {
			return commandUsageError(cmd, err)
		}
		if _, err := apiArgs(options); err != nil {
			return commandUsageError(cmd, errors.New("JSON from argument must be an object"))
		}
		if ratio < 1 || ratio > 99 {
			return commandUsageError(cmd, errors.New("ratio must be between 1 and 99"))
		}
		axis, side, fraction, err := parseSplitPlacement(direction, ratio)
		if err != nil {
			return commandUsageError(cmd, err)
		}
		var hostID string
		if host != "" {
			hostID, err = t.serverHostID(cmd, host)
			if err != nil {
				return err
			}
		}
		ids, err := t.listSessionIDs(cmd, session, false)
		if err != nil {
			return err
		}
		useSplit := asJSON || !focus || len(options) != 0 || label != "" || window != "" || block != "" || hostID != "" ||
			cmd.Flags().Changed("split") || cmd.Flags().Changed("ratio")
		if !useSplit {
			raw, err := t.callAPIMethod(cmd, "", "server.version", nil)
			if err != nil {
				return err
			}
			var version versionInfo
			if err := json.Unmarshal(raw, &version); err != nil {
				return err
			}
			useSplit = version.Revision >= control.PreviewRevision
		}
		if useSplit {
			lookup := placementLookup{endpoint: t, cmd: cmd, session: ids[0]}
			anchor, err := lookup.block(block, window)
			if err != nil {
				return err
			}
			node := map[string]any{"flavor": args[0]}
			if label != "" {
				node["label"] = label
			}
			if options != nil {
				node["options"] = options
			}
			if hostID != "" {
				node["host"] = hostID
			}
			raw, err := json.Marshal(map[string]any{"session_id": ids[0], "anchor_id": anchor, "direction": axis,
				"side": side, "ratio": fraction, "focus": focus, "layout": map[string]any{"block": node}})
			if err != nil {
				return err
			}
			reply, err := t.callAPIMethod(cmd, "", "session.new_split", raw)
			if err != nil {
				return hostCreationError(host, err)
			}
			return writeBlockCreationResult(cmd, reply, asJSON)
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
	cmd.Flags().StringVarP(&window, "window", "w", "", "use window WINDOW")
	cmd.Flags().StringVarP(&block, "block", "b", "", "use BLOCK as the split anchor")
	cmd.Flags().StringVarP(&host, "host", "H", "", "run the block on HOST")
	cmd.Flags().StringVar(&label, "label", "", "set the new block label")
	cmd.Flags().StringVar(&direction, "split", "right", "place left, right, above or below")
	cmd.Flags().Float64Var(&ratio, "ratio", 50, "percentage of the split for the new block")
	cmd.Flags().BoolVar(&focus, "focus", true, "focus the new block")
	cmd.Flags().BoolVar(&asJSON, "json", false, "output the creation result as JSON")
	return cmd
}
