package cli

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"slices"
	"time"

	"github.com/spf13/cobra"
)

type listedClient struct {
	ID   string `json:"client_id"`
	Info struct {
		Kind  string `json:"kind"`
		Label string `json:"label"`
		Name  string `json:"name"`
	} `json:"info"`
	Principal       principalReport `json:"principal"`
	Connected       time.Time       `json:"connected_at"`
	ConnectionState string          `json:"connection_state"`
}

func (t *endpoint) newClientCommand() *cobra.Command {
	cmd := &cobra.Command{Use: "client", RunE: func(cmd *cobra.Command, _ []string) error {
		return cmd.Help()
	}}
	cmd.AddCommand(t.newClientListCommand(), t.newClientInspectCommand())
	return cmd
}

func (t *endpoint) newClientListCommand() *cobra.Command {
	var session string
	var all, asJSON, quiet, short bool
	cmd := &cobra.Command{Use: "ls", Aliases: []string{"list"}, Args: cobra.NoArgs, RunE: func(cmd *cobra.Command, _ []string) error {
		return t.clientList(cmd, session, all, asJSON, quiet, short)
	}}
	cmd.Flags().StringVarP(&session, "session", "s", "", "use session")
	cmd.Flags().BoolVar(&all, "all", false, "include command line clients")
	listFlags(cmd, &asJSON, &quiet, &short)
	return cmd
}

func (t *endpoint) clientList(cmd *cobra.Command, session string, all, asJSON, quiet, short bool) error {
	var input json.RawMessage
	if session != "" {
		ids, err := t.listSessionIDs(cmd, session, false)
		if err != nil {
			return err
		}
		input, _ = json.Marshal(map[string]string{"session_id": ids[0]})
	}
	raw, err := t.callAPIMethod(cmd, "", "client.list", input)
	if err != nil {
		return tooOldError(err, cmd.CommandPath(), "client.list")
	}
	out := cmd.OutOrStdout()
	if asJSON {
		_, err = fmt.Fprintln(out, string(raw))
		return err
	}
	var result struct {
		Clients []listedClient `json:"clients"`
	}
	if err := json.Unmarshal(raw, &result); err != nil {
		return err
	}
	if !all {
		result.Clients = slices.DeleteFunc(result.Clients, func(c listedClient) bool { return c.Info.Kind == "cli" })
	}
	if quiet {
		return renderListQuiet(out, result.Clients, short, func(c listedClient) (string, error) { return c.ID, nil })
	}
	// ? The fixture one-shot call does not provide its own client ID to the renderer.
	return renderClientTable(out, result.Clients, short, "", time.Now())
}

func renderClientTable(out io.Writer, clients []listedClient, short bool, ownID string, now time.Time) error {
	return renderListTable(out, "label\tclient\tkind\tprincipal\tage\tid", clients, func(_ int, c listedClient) ([]string, error) {
		age := ""
		if !c.Connected.IsZero() {
			age = describeAge(now.Sub(c.Connected))
		}
		return []string{c.Info.Label, c.Info.Name, c.Info.Kind, describeClientPrincipal(c, ownID), age, formatListID(c.ID, short)}, nil
	})
}

func describeClientPrincipal(client listedClient, ownID string) string {
	text := describePrincipal(client.Principal)
	if ownID != "" && client.ID == ownID {
		text += " (you)"
	}
	if client.ConnectionState == "lost" {
		text += " (connection lost)"
	}
	return text
}

func (t *endpoint) newClientInspectCommand() *cobra.Command {
	var asJSON bool
	cmd := &cobra.Command{Use: "inspect [CLIENT]", Args: cobra.MaximumNArgs(1), ValidArgsFunction: t.completeClient, RunE: func(cmd *cobra.Command, args []string) error {
		selector := t.clientQuery()
		if len(args) > 0 {
			selector = args[0]
		}
		return t.clientInspect(cmd, selector, asJSON)
	}}
	cmd.Flags().BoolVar(&asJSON, "json", false, "write JSON")
	return cmd
}

func (t *endpoint) clientInspect(cmd *cobra.Command, selector string, asJSON bool) error {
	// ? The fixture resolves the selector from client.list rather than native target discovery.
	client, err := t.resolveClient(cmd, selector)
	if err != nil {
		return err
	}
	payload, _ := json.Marshal(map[string]string{"client_id": client.ID})
	raw, err := t.callAPIMethod(cmd, "", "client.inspect", payload)
	if err != nil {
		return tooOldError(err, cmd.CommandPath(), "client.inspect")
	}
	if asJSON {
		_, err = fmt.Fprintln(cmd.OutOrStdout(), string(raw))
		return err
	}
	return renderClientInspect(cmd, raw)
}

func (t *endpoint) resolveClient(cmd *cobra.Command, selector string) (listedClient, error) {
	raw, err := t.callAPIMethod(cmd, "", "client.list", nil)
	if err != nil {
		return listedClient{}, err
	}
	var result struct {
		Clients []listedClient `json:"clients"`
	}
	if err := json.Unmarshal(raw, &result); err != nil {
		return listedClient{}, err
	}
	if selector != "" {
		return matchPlacement(result.Clients, selector, func(c listedClient) (string, string) { return c.ID, c.Info.Label })
	}
	var app listedClient
	for _, c := range result.Clients {
		if c.Info.Kind != "app" {
			continue
		}
		if app.ID != "" {
			return listedClient{}, errors.New("more than one app client is connected")
		}
		app = c
	}
	if app.ID == "" {
		return listedClient{}, errors.New("no app client is connected")
	}
	return app, nil
}

func renderClientInspect(cmd *cobra.Command, raw json.RawMessage) error {
	var result struct {
		Client  listedClient      `json:"client"`
		Actions []availableAction `json:"actions"`
	}
	if err := json.Unmarshal(raw, &result); err != nil {
		return err
	}
	// ? The fixture reuses the client list columns rather than the native detail layout.
	if err := renderClientTable(cmd.OutOrStdout(), []listedClient{result.Client}, false, "", time.Now()); err != nil {
		return err
	}
	if len(result.Actions) > 0 {
		return renderActions(cmd, result.Actions)
	}
	return nil
}
