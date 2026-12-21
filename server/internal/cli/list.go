package cli

import (
	"encoding/json"
	"fmt"
	"io"
	"strings"
	"text/tabwriter"

	"github.com/spf13/cobra"
)

func listFlags(cmd *cobra.Command, asJSON, quiet, short *bool) {
	cmd.Flags().BoolVar(asJSON, "json", false, "write JSON")
	cmd.Flags().BoolVarP(quiet, "quiet", "q", false, "write IDs only")
	cmd.Flags().BoolVar(short, "short", true, "write short IDs")
}

// ? Fixture IDs use their last eight bytes instead of the SDK ID interface.
func formatShortID(id string) string {
	if len(id) > 8 {
		return id[len(id)-8:]
	}
	return id
}

func formatListID(id string, short bool) string {
	if short {
		return formatShortID(id)
	}
	return id
}

func formatShortBlockOwner(owner string, short bool) string {
	if strings.HasPrefix(owner, "client:") {
		return formatListID(owner, short)
	}
	return owner
}

// ? The fixture uses plain tabular output rather than native styled cells.
func renderListTable[T any](out io.Writer, header string, rows []T, fields func(int, T) ([]string, error)) error {
	table := tabwriter.NewWriter(out, 0, 4, 2, ' ', 0)
	if _, err := fmt.Fprintln(table, header); err != nil {
		return err
	}
	for i, row := range rows {
		cells, err := fields(i, row)
		if err != nil {
			return err
		}
		if _, err := fmt.Fprintln(table, strings.Join(cells, "\t")); err != nil {
			return err
		}
	}
	return table.Flush()
}

func renderListQuiet[T any](out io.Writer, rows []T, short bool, id func(T) (string, error)) error {
	for _, row := range rows {
		value, err := id(row)
		if err != nil {
			return err
		}
		if _, err := fmt.Fprintln(out, formatListID(value, short)); err != nil {
			return err
		}
	}
	return nil
}

func renderListJSON[T any](out io.Writer, rows []T) error {
	if rows == nil {
		rows = []T{}
	}
	return json.NewEncoder(out).Encode(rows)
}

// ? The fixture does not have the native terminal/verbosity probe.
func renderEmptyListHint(cmd *cobra.Command, hint string) error {
	_, err := fmt.Fprintln(cmd.ErrOrStderr(), hint)
	return err
}
