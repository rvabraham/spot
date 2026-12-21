package cli

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"sort"
	"text/tabwriter"

	"github.com/spf13/cobra"
	control "github.com/rvabraham/spot/server/internal/server/http"
)

func (t *endpoint) newAPIListCommand() *cobra.Command {
	var asJSON, quiet bool
	cmd := &cobra.Command{Use: "list", Aliases: []string{"ls"}, Args: cobra.NoArgs, RunE: func(cmd *cobra.Command, _ []string) error {
		return t.listAPIMethods(cmd, asJSON, quiet)
	}}
	cmd.Flags().BoolVarP(&quiet, "quiet", "q", false, "print names only")
	cmd.Flags().BoolVar(&asJSON, "json", false, "write API help as JSON")
	return cmd
}
func (t *endpoint) listAPIMethods(cmd *cobra.Command, asJSON, quiet bool) error {
	if asJSON && quiet {
		return errors.New("--quiet and --json are mutually exclusive")
	}
	raw, entries, err := t.fetchAPIHelp(cmd)
	if err != nil {
		return err
	}
	out := cmd.OutOrStdout()
	if asJSON {
		return renderAPIJSON(out, raw, false)
	}
	if quiet {
		return renderAPIListNames(out, entries)
	}
	var help apiHelp
	if err := json.Unmarshal(raw, &help); err != nil {
		return err
	}
	return renderAPIList(out, help)
}

func renderAPIList(out io.Writer, help apiHelp) error {
	w := tabwriter.NewWriter(out, 0, 0, 2, ' ', 0)
	render := func(title string, entries []json.RawMessage) error {
		if _, err := fmt.Fprintf(w, "%s\nMETHOD\tDESCRIPTION\n", title); err != nil {
			return err
		}
		methods := make([]control.Descriptor, 0, len(entries))
		for _, raw := range entries {
			var method control.Descriptor
			if err := json.Unmarshal(raw, &method); err != nil {
				return err
			}
			methods = append(methods, method)
		}
		sort.Slice(methods, func(i, j int) bool { return methods[i].Invoke.Method < methods[j].Invoke.Method })
		for _, method := range methods {
			if _, err := fmt.Fprintf(w, "%s\t%s\n", method.Invoke.Method, method.Description); err != nil {
				return err
			}
		}
		return w.Flush()
	}
	if err := render("API methods", help.Methods); err != nil {
		return err
	}
	var blocks []json.RawMessage
	for _, block := range help.Blocks {
		blocks = append(blocks, block.Methods...)
	}
	if len(blocks) == 0 {
		return nil
	}
	if _, err := fmt.Fprintln(out); err != nil {
		return err
	}
	return render("Block methods", blocks)
}

func renderAPIListNames(out io.Writer, entries map[string]json.RawMessage) error {
	names := make([]string, 0, len(entries))
	for name := range entries {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		if _, err := fmt.Fprintln(out, name); err != nil {
			return err
		}
	}
	return nil
}
