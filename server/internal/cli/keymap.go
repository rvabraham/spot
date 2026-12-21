package cli

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"text/tabwriter"

	"github.com/spf13/cobra"
)

func (t *endpoint) newKeymapCommand() *cobra.Command {
	var file string
	var asJSON bool
	cmd := &cobra.Command{Use: "keymap", Args: cobra.NoArgs, RunE: func(cmd *cobra.Command, _ []string) error {
		return t.keymap(cmd, file, asJSON)
	}}
	cmd.Flags().StringVar(&file, "request", "", "send a keymap request from this file (or - for stdin)")
	cmd.Flags().BoolVar(&asJSON, "json", false, "output the response as JSON")
	return cmd
}

type keymapResult struct {
	Bindings []struct {
		Keys   []string        `json:"keys"`
		Action string          `json:"action"`
		Args   json.RawMessage `json:"args"`
		Source string          `json:"source"`
		Mode   string          `json:"mode"`
	} `json:"bindings"`
	Modes []struct {
		Name      string     `json:"name"`
		Exclusive bool       `json:"exclusive"`
		Blocked   [][]string `json:"blocked"`
	} `json:"modes"`
	Diagnostics []struct {
		Severity string `json:"severity"`
		Source   string `json:"source"`
		Message  string `json:"message"`
	} `json:"diagnostics"`
}

func (t *endpoint) keymap(cmd *cobra.Command, file string, asJSON bool) error {
	request, err := readKeymapRequest(cmd, file)
	if err != nil {
		return err
	}
	raw, err := t.callAPIMethod(cmd, "", "client.keymap", request)
	if err != nil {
		return err
	}
	var view keymapResult
	if err := json.Unmarshal(raw, &view); err != nil {
		return err
	}
	if asJSON {
		_, err = fmt.Fprintln(cmd.OutOrStdout(), string(raw))
	} else {
		err = renderKeymap(cmd, view)
	}
	if err != nil {
		return err
	}
	for _, d := range view.Diagnostics {
		if d.Severity == "error" {
			return errors.New("keymap has errors")
		}
	}
	return nil
}

func readKeymapRequest(cmd *cobra.Command, file string) (json.RawMessage, error) {
	if file == "" {
		return nil, nil
	}
	if file != "-" {
		file = "@" + file
	}
	raw, err := readCallArgs(cmd, []string{file})
	if err != nil {
		return nil, err
	}
	if _, err := apiArgs(raw); err != nil {
		return nil, err
	}
	return raw, nil
}

func renderKeymap(cmd *cobra.Command, view keymapResult) error {
	out := tabwriter.NewWriter(cmd.OutOrStdout(), 0, 4, 2, ' ', 0)
	fmt.Fprintln(out, "KEY\tACTION\tARGS\tSOURCE")
	for _, b := range view.Bindings {
		key := strings.Join(b.Keys, ">")
		if b.Mode != "" {
			key = b.Mode + "/" + key
		}
		fmt.Fprintf(out, "%s\t%s\t%s\t%s\n", key, b.Action, formatKeymapArgs(b.Args), b.Source)
	}
	renderKeymapModes(out, view)
	for _, d := range view.Diagnostics {
		fmt.Fprintf(out, "%s\t%s\t%s\n", d.Severity, d.Source, d.Message)
	}
	return out.Flush()
}

func renderKeymapModes(out *tabwriter.Writer, view keymapResult) {
	if len(view.Modes) == 0 {
		return
	}
	fmt.Fprintln(out, "\nMODE\tEXCLUSIVE\tBLOCKED")
	for _, m := range view.Modes {
		keys := make([]string, 0, len(m.Blocked))
		for _, seq := range m.Blocked {
			keys = append(keys, strings.Join(seq, ">"))
		}
		fmt.Fprintf(out, "%s\t%t\t%s\n", m.Name, m.Exclusive, strings.Join(keys, ", "))
	}
}

func formatKeymapArgs(raw json.RawMessage) string {
	if len(raw) == 0 {
		return "-"
	}
	var compact bytes.Buffer
	if err := json.Compact(&compact, raw); err != nil {
		return string(raw)
	}
	return compact.String()
}
