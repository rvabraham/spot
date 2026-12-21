package cli

import (
	"encoding/json"
	"fmt"
	"io"

	"github.com/spf13/cobra"
	control "github.com/rvabraham/spot/server/internal/server/http"
)

func (t *endpoint) newAPIDescribeCommand() *cobra.Command {
	var asJSON bool
	cmd := &cobra.Command{Use: "describe METHOD", Args: func(cmd *cobra.Command, args []string) error {
		if err := cobra.ExactArgs(1)(cmd, args); err != nil {
			return err
		}
		return validateAPIMethodName(args[0])
	}, RunE: func(cmd *cobra.Command, args []string) error {
		return t.describeAPIMethod(cmd, args[0], asJSON)
	}}
	cmd.Flags().BoolVar(&asJSON, "json", false, "write method as JSON")
	return cmd
}
func (t *endpoint) describeAPIMethod(cmd *cobra.Command, name string, asJSON bool) error {
	_, entries, err := t.fetchAPIHelp(cmd)
	if err != nil {
		return err
	}
	entry, ok := findAPIMethod(entries, name)
	if !ok {
		return fmt.Errorf("unknown API method %q", name)
	}
	if asJSON {
		return renderAPIJSON(cmd.OutOrStdout(), entry, false)
	}
	return renderAPIDescription(cmd.OutOrStdout(), entry)
}

func findAPIMethod(entries map[string]json.RawMessage, name string) (json.RawMessage, bool) {
	entry, ok := entries[name]
	return entry, ok
}

// ? This renderer uses fixture headings rather than the native table styles.
func renderAPIDescription(out io.Writer, raw json.RawMessage) error {
	var method struct {
		control.Descriptor
		Request  string   `json:"request_example"`
		Response string   `json:"response_example"`
		Notes    []string `json:"validation_notes"`
	}
	if err := json.Unmarshal(raw, &method); err != nil {
		return err
	}
	if _, err := fmt.Fprintf(out, "%s\n%s\n", method.Invoke.Method, method.Description); err != nil {
		return err
	}
	for _, schema := range []struct {
		title string
		value json.RawMessage
	}{{"Input schema", method.Input}, {"Arguments schema", method.Args}, {"Output schema", method.Output}} {
		if len(schema.value) == 0 || string(schema.value) == "null" {
			continue
		}
		if _, err := fmt.Fprintf(out, "\n%s:\n", schema.title); err != nil {
			return err
		}
		if err := renderRawJSON(out, schema.value); err != nil {
			return err
		}
	}
	for _, example := range []struct{ title, body string }{{"Request example", method.Request}, {"Response example", method.Response}} {
		if example.body == "" {
			continue
		}
		if _, err := fmt.Fprintf(out, "\n%s:\n%s\n", example.title, example.body); err != nil {
			return err
		}
	}
	for _, note := range method.Notes {
		if _, err := fmt.Fprintf(out, "- %s\n", note); err != nil {
			return err
		}
	}
	return nil
}
