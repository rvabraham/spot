package cli

import (
	"encoding/json"
	"fmt"
	"io"
	"time"

	"github.com/spf13/cobra"
)

func (t *endpoint) newSessionInspectCommand() *cobra.Command {
	var asJSON bool
	cmd := &cobra.Command{Use: "inspect [SESSION]", Args: cobra.MaximumNArgs(1), RunE: func(cmd *cobra.Command, args []string) error {
		selector := ""
		if len(args) != 0 {
			selector = args[0]
		}
		ids, err := t.listSessionIDs(cmd, selector, false)
		if err != nil {
			return err
		}
		return t.sessionInspect(cmd, ids[0], asJSON)
	}}
	cmd.Flags().BoolVar(&asJSON, "json", false, "write JSON")
	return cmd
}

func (t *endpoint) sessionInspect(cmd *cobra.Command, id string, asJSON bool) error {
	input, _ := json.Marshal(map[string]string{"session_id": id})
	view, err := t.callAPIMethod(cmd, "", "session.view", input)
	if err != nil {
		return err
	}
	clients, err := t.callAPIMethod(cmd, "", "session.list_clients", input)
	if err != nil {
		return err
	}
	var attached struct {
		Clients json.RawMessage `json:"clients"`
	}
	if err := json.Unmarshal(clients, &attached); err != nil {
		return err
	}

	if asJSON {
		return renderSessionInspectJSON(cmd.OutOrStdout(), view, attached.Clients)
	}
	return renderSessionInspect(cmd.OutOrStdout(), id, view, attached.Clients)
}

// ? The fixture preserves its nested view envelope.
func renderSessionInspectJSON(out io.Writer, view, clients json.RawMessage) error {
	return json.NewEncoder(out).Encode(map[string]json.RawMessage{"view": view, "clients": clients})
}

func renderSessionInspect(out io.Writer, id string, view, clients json.RawMessage) error {
	var summary struct {
		Label string
		placementView
	}
	if err := json.Unmarshal(view, &summary); err != nil {
		return err
	}
	if _, err := fmt.Fprintf(out, "session: %s\nlabel: %s\nactive-window: %s\nwindows: %d\n", id, summary.Label, summary.Active, len(summary.Windows)); err != nil {
		return err
	}
	for _, w := range summary.Windows {
		if _, err := fmt.Fprintf(out, "  %s\t%s\n", w.ID, w.Label); err != nil {
			return err
		}
	}
	return renderSessionClients(out, clients, time.Now())
}

func renderSessionClients(out io.Writer, clients json.RawMessage, now time.Time) error {
	var entries []listedClient
	if len(clients) != 0 {
		if err := json.Unmarshal(clients, &entries); err != nil {
			return err
		}
	}
	if _, err := fmt.Fprintf(out, "clients: %d\n", len(entries)); err != nil {
		return err
	}
	for _, c := range entries {
		age := ""
		if !c.Connected.IsZero() {
			age = describeAge(now.Sub(c.Connected))
		}
		if _, err := fmt.Fprintf(out, "  %s\t%s\t%s\n", c.ID, c.Info.Label, age); err != nil {
			return err
		}
	}
	return nil
}

func describeAge(age time.Duration) string {
	age = max(0, age)
	switch {
	case age < time.Minute:
		return fmt.Sprintf("%ds ago", age/time.Second)
	case age < time.Hour:
		return fmt.Sprintf("%dm ago", age/time.Minute)
	case age < 24*time.Hour:
		return fmt.Sprintf("%dh ago", age/time.Hour)
	default:
		return fmt.Sprintf("%dd ago", age/(24*time.Hour))
	}
}
