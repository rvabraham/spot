package cli

import (
	"encoding/json"
	"fmt"
	"os"
	"strings"

	"github.com/spf13/cobra"
)

type listSession struct {
	ID    string `json:"session_id"`
	Label string `json:"label"`
}

type placementListOptions struct {
	session, window, host   string
	all, json, quiet, short bool
	local                   bool
}

type listSessionCountError struct{ count int }

func (e *listSessionCountError) Error() string {
	return fmt.Sprintf("expected one session, found %d", e.count)
}

func newPlacementListCommand(opts *placementListOptions, withWindow bool, run func(*cobra.Command, placementListOptions) error) *cobra.Command {
	cmd := &cobra.Command{Use: "ls", Aliases: []string{"list"}, Args: cobra.NoArgs, RunE: func(cmd *cobra.Command, _ []string) error {
		return reportMissingPlacement(cmd, run(cmd, *opts))
	}}
	cmd.Flags().StringVarP(&opts.session, "session", "s", "", "use session SESSION")
	if withWindow {
		cmd.Flags().StringVarP(&opts.window, "window", "w", "", "use window WINDOW")
	}
	cmd.Flags().BoolVarP(&opts.all, "all", "A", false, "list every session")
	listFlags(cmd, &opts.json, &opts.quiet, &opts.short)
	return cmd
}

func (t *endpoint) listPlacement(cmd *cobra.Command, opts placementListOptions, kind, method string, render func(*cobra.Command, []json.RawMessage, []string, bool) error) error {
	ids, err := t.selectListSessions(cmd, opts)
	if err != nil {
		return err
	}
	key := kind + "s"
	var results []json.RawMessage
	var items []json.RawMessage
	var sessions []string
	for _, id := range ids {
		args, err := json.Marshal(map[string]string{"session_id": id})
		if err != nil {
			return err
		}
		result, err := t.callAPIMethod(cmd, "", method, args)
		if err != nil {
			skip, err := skipGoneSession(err, opts.all, id)
			if skip {
				continue
			}
			return err
		}
		var fields map[string]json.RawMessage
		if err = json.Unmarshal(result, &fields); err != nil {
			return err
		}
		var rows []json.RawMessage
		if value := fields[key]; value != nil {
			if err = json.Unmarshal(value, &rows); err != nil {
				return err
			}
		}
		if opts.window != "" || opts.local || opts.host != "" {
			rows, err = filterRawBlocks(rows, opts)
			if err != nil {
				return err
			}
			fields[key], err = json.Marshal(rows)
			if err != nil {
				return err
			}
			result, err = json.Marshal(fields)
			if err != nil {
				return err
			}
		}
		if opts.quiet && !opts.json {
			if err := renderListQuiet(cmd.OutOrStdout(), rows, opts.short, func(raw json.RawMessage) (string, error) {
				var ids map[string]json.RawMessage
				var id string
				if err := json.Unmarshal(raw, &ids); err != nil {
					return "", err
				}
				err := json.Unmarshal(ids[kind+"_id"], &id)
				return id, err
			}); err != nil {
				return err
			}
		} else if opts.json {
			results = append(results, result)
		} else {
			items = append(items, rows...)
			for range rows {
				sessions = append(sessions, id)
			}
		}
	}
	if opts.quiet && !opts.json {
		return nil
	}
	if !opts.json {
		if !opts.all {
			sessions = nil
		}
		return render(cmd, items, sessions, opts.short)
	}
	if opts.all {
		return renderListJSON(cmd.OutOrStdout(), results)
	}
	_, err = fmt.Fprintln(cmd.OutOrStdout(), string(results[0]))
	return err
}

// ? Inline lookup covers full IDs, exact labels, and unique short IDs.
func (t *endpoint) listSessionIDs(cmd *cobra.Command, selector string, all bool) ([]string, error) {
	if !all && selector == "" {
		selector = os.Getenv("SPOT_SESSION")
	}
	if !all && strings.HasPrefix(selector, "session:") {
		return []string{selector}, nil
	}
	result, err := t.callAPIMethod(cmd, "", "session.list", nil)
	if err != nil {
		return nil, err
	}
	var response struct {
		Sessions []listSession `json:"sessions"`
	}
	if err = json.Unmarshal(result, &response); err != nil {
		return nil, err
	}
	var ids []string
	for _, s := range response.Sessions {
		if all || selector == "" || s.Label == selector || strings.HasSuffix(s.ID, selector) {
			ids = append(ids, s.ID)
		}
	}
	if !all && len(ids) != 1 {
		if len(ids) == 0 && selector != "" {
			return nil, &targetError{kind: "session", result: targetResult{Query: selector, Status: "not_found"}}
		}
		return nil, &listSessionCountError{count: len(ids)}
	}
	return ids, nil
}

func filterRawBlocks(items []json.RawMessage, opts placementListOptions) ([]json.RawMessage, error) {
	out := make([]json.RawMessage, 0, len(items))
	for _, item := range items {
		var block struct {
			Window string `json:"window_id"`
			Host   string `json:"host"`
		}
		if err := json.Unmarshal(item, &block); err != nil {
			return nil, err
		}
		if opts.window != "" && block.Window != opts.window &&
			(strings.HasPrefix(opts.window, "window:") || !strings.HasSuffix(block.Window, opts.window)) {
			continue
		}
		if opts.host != "" && block.Host != opts.host || opts.local && block.Host != "" {
			continue
		}
		out = append(out, item)
	}
	return out, nil
}

// ? The fixture renders plain tables without native active-window markers or styling.
func renderPlacementList(cmd *cobra.Command, header string, rows []json.RawMessage, sessions []string, short bool, fields func(json.RawMessage, bool) ([]string, error)) error {
	if sessions != nil {
		header = "SESSION\t" + header
	}
	return renderListTable(cmd.OutOrStdout(), header, rows, func(i int, row json.RawMessage) ([]string, error) {
		cells, err := fields(row, short)
		if err != nil {
			return nil, err
		}
		if sessions != nil {
			cells = append([]string{formatListID(sessions[i], short)}, cells...)
		}
		return cells, nil
	})
}
