package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/spf13/cobra"
)

func (t *endpoint) newRunOrSplitCommand(split bool) *cobra.Command {
	var options terminalOptions
	var session, window, block, label, direction string
	var ratio float64
	var focus, asJSON, wait bool
	use := "run -- COMMAND..."
	defaultDirection := ""
	if split {
		use, defaultDirection = "split [-- COMMAND...]", "right"
	}
	cmd := &cobra.Command{
		Use: use, Args: func(cmd *cobra.Command, args []string) error {
			return validateRunOrSplitArgs(cmd, args, !split)
		},
		RunE: func(cmd *cobra.Command, args []string) error {
			_, command := splitNewArgs(cmd, args)
			if direction == "" && (split || cmd.Flags().Changed("split") || cmd.Flags().Changed("ratio") || block != "" || window != "") {
				return errors.New("split direction is required for split placement options")
			}
			return t.createTerminalBlock(cmd, command, runSplitOptions{
				terminal: options, scope: scopeOptions{session: session, window: window},
				anchorQuery: block, label: label, splitDirection: direction,
				ratio: ratio, focus: focus, json: asJSON, wait: wait,
			})
		},
	}
	terminalFlags(cmd, &options)
	cmd.Flags().StringVarP(&session, "session", "s", "", "use session")
	cmd.Flags().StringVarP(&window, "window", "w", "", "use window")
	cmd.Flags().StringVarP(&block, "block", "b", "", "use block as split anchor")
	cmd.Flags().StringVar(&label, "label", "", "label the new block")
	cmd.Flags().StringVar(&direction, "split", defaultDirection, "place left, right, above or below")
	cmd.Flags().Float64Var(&ratio, "ratio", 50, "percentage of the split for the new block")
	cmd.Flags().BoolVar(&focus, "focus", true, "focus the new block")
	cmd.Flags().BoolVar(&asJSON, "json", false, "write JSON")
	cmd.Flags().BoolVar(&wait, "wait", false, "wait for the command to exit")
	return cmd
}

func validateRunOrSplitArgs(cmd *cobra.Command, args []string, requireCommand bool) error {
	positional, command := splitNewArgs(cmd, args)
	if len(positional) != 0 {
		return errors.New("command arguments must follow --")
	}
	if requireCommand && len(command) == 0 {
		return errors.New("command is required after --")
	}
	return nil
}

type runSplitOptions struct {
	terminal                           terminalOptions
	scope                              scopeOptions
	anchorQuery, label, splitDirection string
	ratio                              float64
	focus, json, wait                  bool
}

func (o runSplitOptions) splitPlacement() (axis, side string, ratio float64, err error) {
	return parseSplitPlacement(o.splitDirection, o.ratio)
}

func (t *endpoint) createTerminalBlock(cmd *cobra.Command, command []string, opts runSplitOptions) error {
	node, err := t.terminalBlockInput(cmd, opts.terminal, command, opts.label)
	if err != nil {
		return err
	}
	ids, err := t.listSessionIDs(cmd, opts.scope.session, false)
	if err != nil {
		return err
	}
	payload := map[string]any{"session_id": ids[0], "layout": node, "focus": opts.focus}
	method := "session.new_window"
	if opts.splitDirection != "" {
		axis, side, fraction, err := opts.splitPlacement()
		if err != nil {
			return err
		}
		lookup := placementLookup{endpoint: t, cmd: cmd, session: ids[0]}
		anchor, err := lookup.block(opts.anchorQuery, opts.scope.window)
		if err != nil {
			return err
		}
		method = "session.new_split"
		payload["anchor_id"], payload["direction"], payload["side"], payload["ratio"] = anchor, axis, side, fraction
	}
	raw, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	if opts.wait {
		return t.createAndWaitForTerminal(cmd, ids[0], method, raw, opts.json, opts.terminal.host)
	}
	reply, err := t.callAPIMethod(cmd, "", method, raw)
	if err != nil {
		return hostCreationError(opts.terminal.host, err)
	}
	return writeBlockCreationResult(cmd, reply, opts.json)
}

func (t *endpoint) createAndWaitForTerminal(cmd *cobra.Command, sessionID, method string, raw json.RawMessage, asJSON bool, host string) error {
	ctx := cmd.Context()
	open, cancel := context.WithTimeout(ctx, t.timeout)
	client, err := t.connect(open)
	cancel()
	if err != nil {
		return err
	}
	defer client.Close()
	request := func(method string, raw json.RawMessage) (json.RawMessage, error) {
		return requestWithTimeout(ctx, t.timeout, method, func(ctx context.Context) (json.RawMessage, error) {
			return client.Call(ctx, method, raw)
		})
	}
	call := func(method string, input any, output any) error {
		data, err := json.Marshal(input)
		if err != nil {
			return err
		}
		reply, err := request(method, data)
		if err != nil || output == nil {
			return err
		}
		return json.Unmarshal(reply, output)
	}
	if err := call("session.attach_all", map[string]string{"event_scope": "session"}, nil); err != nil {
		return err
	}
	reply, err := request(method, raw)
	if err != nil {
		return hostCreationError(host, err)
	}
	id, err := createdTerminalID(reply)
	if err != nil {
		return err
	}
	if asJSON {
		var formatted bytes.Buffer
		if err := json.Indent(&formatted, reply, "", "  "); err != nil {
			return err
		}
		reply = formatted.Bytes()
	}
	if err := writeBlockCreationResult(cmd, reply, asJSON); err != nil {
		return err
	}
	payload, code, err := waitForTerminalBlock(ctx, client, call, targetCandidate{Kind: "block", Session: sessionID, Block: id})
	if err != nil || code == 0 {
		return err
	}
	var exit struct {
		Error string `json:"error"`
	}
	_ = json.Unmarshal(payload, &exit)
	if exit.Error == "" {
		exit.Error = fmt.Sprintf("exit status %d", code)
	}
	cmd.PrintErrf("Error: %s\n", exit.Error)
	return &childExitError{status: code, err: errors.New(exit.Error)}
}

func createdTerminalID(raw json.RawMessage) (string, error) {
	var response struct {
		Blocks []string `json:"block_ids"`
	}
	if err := json.Unmarshal(raw, &response); err != nil {
		return "", err
	}
	if len(response.Blocks) != 1 {
		return "", errors.New("expected one new terminal block")
	}
	return response.Blocks[0], nil
}

func writeBlockCreationResult(cmd *cobra.Command, raw json.RawMessage, asJSON bool) error {
	if asJSON {
		_, err := fmt.Fprintln(cmd.OutOrStdout(), string(raw))
		return err
	}
	id, err := createdTerminalID(raw)
	if err != nil {
		return err
	}
	_, err = fmt.Fprintln(cmd.OutOrStdout(), id)
	return err
}
