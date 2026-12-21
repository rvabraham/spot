package cli

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/spf13/cobra"
)

func (t *endpoint) newBlockListCommand() *cobra.Command {
	var opts placementListOptions
	cmd := newPlacementListCommand(&opts, true, t.blockList)
	cmd.Flags().StringVarP(&opts.host, "host", "H", "", "list blocks running on HOST")
	cmd.Flags().BoolVar(&opts.local, "local", false, "list blocks running on this server")
	return cmd
}

func (t *endpoint) blockList(cmd *cobra.Command, opts placementListOptions) error {
	if cmd.Flags().Changed("host") && cmd.Flags().Changed("local") {
		return commandUsageError(cmd, errors.New("if any flags in the group [host local] are set none of the others can be; [host local] were all set"))
	}
	if opts.host != "" {
		id, err := t.serverHostID(cmd, opts.host)
		if err != nil {
			return err
		}
		opts.host = id
	}
	return t.listPlacement(cmd, opts, "block", "session.list_blocks", renderBlockList)
}

func (t *endpoint) serverHostID(cmd *cobra.Command, selector string) (string, error) {
	hosts, err := t.readHosts(cmd)
	if err != nil {
		return "", err
	}
	labels := make([]string, 0, len(hosts))
	for _, host := range hosts {
		if id, label := host.field("id"), host.field("label"); id == selector || strings.EqualFold(label, selector) {
			return id, nil
		} else {
			labels = append(labels, label)
		}
	}
	available := "It has no hosts."
	if len(labels) > 0 {
		available = "Its hosts are: " + strings.Join(labels, ", ") + "."
	}
	err = fmt.Errorf("the server has no host %q in its host list. %s", selector, available)
	cmd.PrintErrf("Error: %v\n", err)
	return "", withExitStatus(3, err)
}

func hostCreationError(host string, err error) error {
	if host == "" || err == nil {
		return err
	}
	return fmt.Errorf("cannot create the block on host %q: %w", host, err)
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
