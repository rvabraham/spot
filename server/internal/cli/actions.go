package cli

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"text/tabwriter"

	"github.com/spf13/cobra"
)

type availableAction struct {
	Name        string          `json:"name"`
	Kind        string          `json:"kind,omitempty"`
	Title       string          `json:"title,omitempty"`
	Description string          `json:"description,omitempty"`
	Category    string          `json:"category,omitempty"`
	Keywords    string          `json:"keywords,omitempty"`
	Args        json.RawMessage `json:"args,omitempty"`
}

func (t *endpoint) newActionsCommand() *cobra.Command {
	var asJSON bool
	cmd := &cobra.Command{Use: "actions", Args: cobra.NoArgs, RunE: func(cmd *cobra.Command, _ []string) error {
		actions, err := t.actions(cmd)
		if err != nil {
			return err
		}
		if asJSON {
			return json.NewEncoder(cmd.OutOrStdout()).Encode(actions)
		}
		return renderActions(cmd, actions)
	}}
	cmd.Flags().BoolVar(&asJSON, "json", false, "output actions as JSON")
	return cmd
}

// ? No configured Lua actions are available in the fixture.
func (t *endpoint) actions(cmd *cobra.Command) ([]availableAction, error) {
	items := []availableAction{}
	selector := t.clientQuery()
	if selector != "" {
		client, err := t.resolveClient(cmd, selector)
		if err != nil {
			return nil, err
		}
		args, _ := json.Marshal(map[string]string{"client_id": client.ID})
		raw, err := t.callAPIMethod(cmd, "", "client.inspect", args)
		if err != nil {
			return nil, tooOldError(err, cmd.CommandPath(), "client.inspect")
		}
		result := struct {
			Actions []availableAction `json:"actions"`
		}{items}
		err = json.Unmarshal(raw, &result)
		return result.Actions, err
	}
	raw, err := t.callAPIMethod(cmd, "", "client.keymap", nil)
	if err != nil {
		return nil, tooOldError(err, cmd.CommandPath(), "client.keymap")
	}
	result := struct {
		Actions []availableAction `json:"actions"`
	}{items}
	err = json.Unmarshal(raw, &result)
	return result.Actions, err
}

func renderActions(cmd *cobra.Command, items []availableAction) error {
	out := tabwriter.NewWriter(cmd.OutOrStdout(), 0, 4, 2, ' ', 0)
	fmt.Fprintln(out, "ACTION\tARGS\tTITLE")
	for _, action := range items {
		fmt.Fprintf(out, "%s\t%s\t%s\n", action.Name, describeActionArgs(action.Args), action.Title)
	}
	return out.Flush()
}

func describeActionArgs(raw json.RawMessage) string {
	var schema struct {
		Properties map[string]json.RawMessage `json:"properties"`
		Required   []string                   `json:"required"`
	}
	if json.Unmarshal(raw, &schema) != nil {
		return ""
	}
	names := make([]string, 0, len(schema.Properties))
	for name := range schema.Properties {
		if !slices.Contains(schema.Required, name) {
			name += "?"
		}
		names = append(names, name)
	}
	slices.Sort(names)
	return strings.Join(names, ", ")
}
