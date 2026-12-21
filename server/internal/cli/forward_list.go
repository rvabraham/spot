package cli

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strconv"

	"github.com/spf13/cobra"
)

const tunnelCreator = "com.superlogical.tunnel"

type forwardListRow struct {
	Session     string `json:"session,omitempty"`
	ID          string `json:"id"`
	State       string `json:"state"`
	Direction   string `json:"direction"`
	Client      string `json:"client"`
	Listen      string `json:"listen"`
	Connect     string `json:"connect"`
	Connections int    `json:"conns"`
	clientLabel string
}

func (t *endpoint) newForwardListCommand() *cobra.Command {
	var scope scopeOptions
	var all, asJSON, quiet, short bool
	cmd := &cobra.Command{Use: "ls", Aliases: []string{"list"}, Args: cobra.NoArgs, RunE: func(cmd *cobra.Command, _ []string) error {
		if all && scope.session != "" {
			return errors.New("--all conflicts with --session")
		}
		return t.forwardList(cmd, scope.session, all, asJSON, quiet, short)
	}}
	scopeFlags(cmd, &scope)
	cmd.Flags().BoolVarP(&all, "all", "A", false, "list forwards in every session")
	cmd.Flags().BoolVar(&asJSON, "json", false, "output forwards as JSON")
	cmd.Flags().BoolVarP(&quiet, "quiet", "q", false, "print IDs only")
	cmd.Flags().BoolVar(&short, "short", true, "show short IDs")
	return cmd
}

func (t *endpoint) forwardList(cmd *cobra.Command, selector string, all, asJSON, quiet, short bool) error {
	ids, err := t.listSessionIDs(cmd, selector, all)
	if err != nil {
		return err
	}
	rows := make([]forwardListRow, 0)
	for _, id := range ids {
		list, err := t.readForwardList(cmd, id)
		if err != nil {
			return err
		}
		for _, row := range list {
			if all {
				row.Session = id
			}
			rows = append(rows, row)
		}
	}
	if asJSON {
		return renderForwardListJSON(cmd.OutOrStdout(), rows)
	}
	if err := renderForwardList(cmd.OutOrStdout(), rows, all, quiet, short); err != nil {
		return err
	}
	if !quiet {
		return t.warnOrphanedForwards(cmd, rows, selector, all)
	}
	return nil
}

// ? The fixture has no native tunnel transport; listing uses the documented block API.
func (t *endpoint) readForwardList(cmd *cobra.Command, session string) ([]forwardListRow, error) {
	var result struct {
		Blocks []struct {
			placementBlock
			Owner string `json:"owner"`
		} `json:"blocks"`
	}
	lookup := placementLookup{endpoint: t, cmd: cmd, session: session}
	if err := lookup.read("session.list_blocks", &result); err != nil {
		return nil, err
	}
	var rows []forwardListRow
	var clients map[string]struct{ label, state string }
	for _, block := range result.Blocks {
		if block.Creator != tunnelCreator {
			continue
		}
		if clients == nil {
			var result struct {
				Clients []listedClient `json:"clients"`
			}
			if err := lookup.read("session.list_clients", &result); err != nil {
				return nil, err
			}
			clients = make(map[string]struct{ label, state string }, len(result.Clients))
			for _, c := range result.Clients {
				clients[c.ID] = struct{ label, state string }{c.Info.Label, c.ConnectionState}
			}
		}
		input, _ := json.Marshal(map[string]string{"session_id": session, "block_id": block.ID})
		raw, err := t.callAPIMethod(cmd, "", tunnelCreator+".info", input)
		if err != nil {
			return nil, err
		}
		var info struct {
			Flavor        string `json:"flavor"`
			Target        string `json:"target"`
			Address       string `json:"address"`
			ClientAddress string `json:"client_address"`
			ClientTarget  string `json:"client_target"`
			LastOwner     string `json:"last_owner"`
			Connections   int    `json:"connections"`
		}
		if err := json.Unmarshal(raw, &info); err != nil {
			return nil, err
		}
		row := forwardListRow{ID: block.ID, Connections: info.Connections, Client: block.Owner, State: "active"}
		if block.Owner == "" {
			row.Client, row.State = info.LastOwner, "orphaned"
			if clients[info.LastOwner].state == "lost" {
				row.State = "away"
			}
		}
		row.clientLabel = clients[row.Client].label
		switch info.Flavor {
		case "dial":
			row.Direction, row.Listen, row.Connect = "client -> server", info.ClientAddress, info.Target
		case "listen":
			row.Direction, row.Listen, row.Connect = "server -> client", info.Address, info.ClientTarget
		default:
			return nil, fmt.Errorf("unexpected tunnel flavor %q", info.Flavor)
		}
		rows = append(rows, row)
	}
	return rows, nil
}

func renderForwardList(out io.Writer, rows []forwardListRow, all, quiet, short bool) error {
	if quiet {
		return renderListQuiet(out, rows, short, func(row forwardListRow) (string, error) { return row.ID, nil })
	}
	header := "STATE\tID\tDIRECTION\tCLIENT\tLISTEN\tCONNECT\tCONNS"
	if all {
		header = "SESSION\t" + header
	}
	return renderListTable(out, header, rows, func(_ int, row forwardListRow) ([]string, error) {
		listen, connect := row.Listen, row.Connect
		if listen == "" {
			listen = "-"
		}
		if connect == "" {
			connect = "-"
		}
		fields := []string{row.State, formatListID(row.ID, short), row.Direction, formatForwardClient(row.Client, row.clientLabel, short), listen, connect, strconv.Itoa(row.Connections)}
		if all {
			fields = append([]string{row.Session}, fields...)
		}
		return fields, nil
	})
}

func renderForwardListJSON(out io.Writer, rows []forwardListRow) error {
	encoder := json.NewEncoder(out)
	encoder.SetIndent("", "  ")
	return encoder.Encode(struct {
		Forwards []forwardListRow `json:"forwards"`
	}{rows})
}

func (t *endpoint) warnOrphanedForwards(cmd *cobra.Command, rows []forwardListRow, selector string, all bool) error {
	for _, warning := range orphanedForwardsWarnings(rows, selector, all) {
		if _, err := fmt.Fprintln(cmd.ErrOrStderr(), warning); err != nil {
			return err
		}
	}
	return nil
}

func orphanedForwardsWarnings(rows []forwardListRow, selector string, all bool) []string {
	var warnings []string
	counts := make(map[string]int)
	var sessions []string
	for _, row := range rows {
		if row.State != "orphaned" {
			continue
		}
		if counts[row.Session] == 0 {
			sessions = append(sessions, row.Session)
		}
		counts[row.Session]++
	}
	for _, session := range sessions {
		scope, flag := "", ""
		if all {
			scope, flag = " in session "+session, fmt.Sprintf(" -s %q", session)
		} else if selector != "" {
			flag = fmt.Sprintf(" -s %q", selector)
		}
		if count := counts[session]; count == 1 {
			warnings = append(warnings, fmt.Sprintf("warning: 1 forward%s has no client; close it with spot forward close --orphaned%s", scope, flag))
		} else {
			warnings = append(warnings, fmt.Sprintf("warning: %d forwards%s have no client; close them with spot forward close --orphaned%s", count, scope, flag))
		}
	}
	return warnings
}

func formatForwardClient(id, label string, short bool) string {
	if label != "" {
		return label
	}
	if id == "" {
		return "-"
	}
	return formatListID(id, short)
}
