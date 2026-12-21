package cli

import (
	"errors"
	"slices"

	"github.com/spf13/cobra"
)

func (t *endpoint) newForwardCloseCommand() *cobra.Command {
	var scope scopeOptions
	var orphaned, all bool
	cmd := &cobra.Command{Use: "close [FORWARD...]", RunE: func(cmd *cobra.Command, args []string) error {
		if all && orphaned || len(args) > 0 && (all || orphaned) || len(args) == 0 && !all && !orphaned {
			return errors.New("provide forward IDs, --orphaned, or --all")
		}
		if len(args) == 0 {
			return t.forwardCloseAll(cmd, scope.session, orphaned)
		}
		return t.forwardClose(cmd, scope.session, args)
	}}
	scopeFlags(cmd, &scope)
	cmd.Flags().BoolVar(&orphaned, "orphaned", false, "close every orphaned forward")
	cmd.Flags().BoolVar(&all, "all", false, "close every forward")
	return cmd
}

func (t *endpoint) forwardClose(cmd *cobra.Command, selector string, queries []string) error {
	ids, err := t.listSessionIDs(cmd, selector, false)
	if err != nil {
		return err
	}
	rows, err := t.readForwardList(cmd, ids[0])
	if err != nil {
		return err
	}
	return closeForwards(rows, queries, func(blocks []string) error {
		return t.closeBlocks(cmd, ids[0], blocks)
	})
}

func closeForwards(rows []forwardListRow, queries []string, closeBlocks func([]string) error) error {
	blocks := make([]string, 0, len(queries))
	for _, query := range queries {
		row, err := matchPlacement(rows, query, func(row forwardListRow) (string, string) { return row.ID, "" })
		if err != nil {
			return withExitStatus(3, err)
		}
		if !slices.Contains(blocks, row.ID) {
			blocks = append(blocks, row.ID)
		}
	}
	return closeBlocks(blocks)
}

func (t *endpoint) forwardCloseAll(cmd *cobra.Command, selector string, orphaned bool) error {
	ids, err := t.listSessionIDs(cmd, selector, false)
	if err != nil {
		return err
	}
	rows, err := t.readForwardList(cmd, ids[0])
	if err != nil {
		return err
	}
	return closeAllForwards(rows, orphaned, func(blocks []string) error {
		return t.closeBlocks(cmd, ids[0], blocks)
	})
}

func closeAllForwards(rows []forwardListRow, orphaned bool, closeBlocks func([]string) error) error {
	var blocks []string
	for _, row := range rows {
		if !orphaned || row.State == "orphaned" {
			blocks = append(blocks, row.ID)
		}
	}
	return closeBlocks(blocks)
}
