package cli

import (
	"encoding/json"
	"errors"
	"fmt"
	"strconv"

	"github.com/spf13/cobra"
)

func (t *endpoint) newWindowListCommand() *cobra.Command {
	return newPlacementListCommand(&placementListOptions{}, false, t.windowList)
}

func (t *endpoint) windowList(cmd *cobra.Command, opts placementListOptions) error {
	return t.listPlacement(cmd, opts, "window", "session.view", renderWindowList)
}

func (t *endpoint) selectListSessions(cmd *cobra.Command, opts placementListOptions) ([]string, error) {
	if opts.all && opts.session != "" {
		return nil, fmt.Errorf("--all and --session are mutually exclusive")
	}
	// ? The fixture resolves sessions with one-shot requests rather than the shared attachment.
	ids, err := t.listSessionIDs(cmd, opts.session, opts.all)
	var countErr *listSessionCountError
	if opts.json && !opts.all && opts.session == "" && errors.As(err, &countErr) && countErr.count > 1 {
		return nil, listJSONSessionError(cmd.CommandPath())
	}
	return ids, err
}

func skipGoneSession(err error, all bool, id string) (bool, error) {
	if err == nil || err.Error() != "session_not_found" {
		return false, err
	}
	if all {
		return true, nil
	}
	return false, &targetError{kind: "session", result: targetResult{Query: id, Status: "not_found", Reason: "the session was destroyed"}}
}

func listJSONSessionError(command string) error {
	return fmt.Errorf("%s --json requires one session. Pass -s SESSION", command)
}

func renderWindowList(cmd *cobra.Command, rows []json.RawMessage, sessions []string, short bool) error {
	return renderPlacementList(cmd, "LABEL\tID\tBLOCKS", rows, sessions, short, func(raw json.RawMessage, short bool) ([]string, error) {
		var row struct {
			Label  string `json:"label"`
			ID     string `json:"window_id"`
			Layers []struct {
				Blocks []json.RawMessage `json:"blocks"`
			} `json:"layers"`
		}
		err := json.Unmarshal(raw, &row)
		count := 0
		for _, layer := range row.Layers {
			count += len(layer.Blocks)
		}
		return []string{row.Label, formatListID(row.ID, short), strconv.Itoa(count)}, err
	})
}
