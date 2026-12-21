package cli

import (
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
	node, err := opts.terminal.blockInput(command, opts.label)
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
		return t.createAndWaitTerminal(cmd, ids[0], method, raw, opts.json)
	}
	reply, err := t.callAPIMethod(cmd, "", method, raw)
	if err != nil {
		return err
	}
	return writeTerminalCreationResult(cmd, reply, opts.json)
}

func (t *endpoint) createAndWaitTerminal(cmd *cobra.Command, sessionID, method string, raw json.RawMessage, asJSON bool) error {
	ctx := cmd.Context()
	open, cancel := context.WithTimeout(ctx, t.timeout)
	client, err := t.openControl(open)
	cancel()
	if err != nil {
		return err
	}
	defer client.Close()
	call := t.waitCall(ctx, client)
	if err := call("session.attach", map[string]string{"session_id": sessionID}, nil); err != nil {
		return err
	}
	var reply json.RawMessage
	if err := call(method, raw, &reply); err != nil {
		return err
	}
	if err := writeTerminalCreationResult(cmd, reply, asJSON); err != nil {
		return err
	}
	var result struct {
		Blocks []string `json:"block_ids"`
	}
	if err := json.Unmarshal(reply, &result); err != nil {
		return err
	}
	if len(result.Blocks) != 1 {
		return errors.New("expected one new terminal block")
	}
	_, code, err := waitForTerminalBlock(ctx, client, call, targetCandidate{Kind: "block", Session: sessionID, Block: result.Blocks[0]})
	if err != nil {
		return err
	}
	return waitExitError(code)
}

// ? Frame metadata in JSON is the fixture's creation result.
func writeTerminalCreationResult(cmd *cobra.Command, raw json.RawMessage, asJSON bool) error {
	if asJSON {
		_, err := fmt.Fprintln(cmd.OutOrStdout(), string(raw))
		return err
	}
	var response struct {
		Blocks []string `json:"block_ids"`
	}
	if err := json.Unmarshal(raw, &response); err != nil {
		return err
	}
	if len(response.Blocks) != 1 {
		return errors.New("expected one new terminal block")
	}
	_, err := fmt.Fprintln(cmd.OutOrStdout(), response.Blocks[0])
	return err
}
