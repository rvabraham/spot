package cli

import (
	"encoding/json"
	"fmt"

	"github.com/spf13/cobra"
)

func splitNewArgs(cmd *cobra.Command, args []string) (positional, command []string) {
	if n := cmd.ArgsLenAtDash(); n >= 0 {
		return args[:n], args[n:]
	}
	return args, nil
}

func validateNewArgs(allowed int) cobra.PositionalArgs {
	return func(cmd *cobra.Command, args []string) error {
		positional, _ := splitNewArgs(cmd, args)
		return cobra.MaximumNArgs(allowed)(cmd, positional)
	}
}

func (t *endpoint) newSessionCreateCommand() *cobra.Command {
	var options terminalOptions
	var label string
	var asJSON bool
	cmd := &cobra.Command{Use: "new [LABEL] [-- COMMAND...]", Args: validateNewArgs(1), RunE: func(cmd *cobra.Command, args []string) error {
		positional, command := splitNewArgs(cmd, args)
		return t.newTerminalSession(cmd, options, positional, command, label, asJSON)
	}}
	terminalFlags(cmd, &options)
	cmd.Flags().StringVar(&label, "window", "", "label the first window")
	cmd.Flags().BoolVar(&asJSON, "json", false, "write JSON")
	return cmd
}

func (t *endpoint) newTerminalSession(cmd *cobra.Command, options terminalOptions, positional, command []string, label string, asJSON bool) error {
	node, err := t.terminalBlockInput(cmd, options, command, "")
	if err != nil {
		return err
	}
	window := map[string]any{"layout": node}
	if label != "" {
		window["window_label"] = label
	}
	payload := map[string]any{"initial_windows": []any{window}}
	if len(positional) != 0 {
		payload["label"] = positional[0]
	}
	// ? The fixture endpoint submits the layout through a one-shot create call.
	return hostCreationError(options.host, t.writeCreation(cmd, "session.create", payload, "session_id", asJSON))
}

func (t *endpoint) writeCreation(cmd *cobra.Command, method string, args map[string]any, idField string, asJSON bool) error {
	request, err := json.Marshal(args)
	if err != nil {
		return err
	}
	reply, err := t.callAPIMethod(cmd, "", method, request)
	if err != nil {
		return err
	}
	if asJSON {
		_, err = fmt.Fprintln(cmd.OutOrStdout(), string(reply))
		return err
	}
	var response map[string]json.RawMessage
	if err = json.Unmarshal(reply, &response); err != nil {
		return err
	}
	var id string
	if err = json.Unmarshal(response[idField], &id); err != nil {
		return err
	}
	_, err = fmt.Fprintln(cmd.OutOrStdout(), id)
	return err
}
