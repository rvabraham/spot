package cli

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/spf13/cobra"
)

func (t *endpoint) newFocusCommand() *cobra.Command {
	var session, window string
	var wrap bool
	cmd := &cobra.Command{Use: "focus TARGET|DIRECTION", Args: func(cmd *cobra.Command, args []string) error {
		if err := cobra.ExactArgs(1)(cmd, args); err != nil {
			return commandUsageError(cmd, err)
		}
		return nil
	}, RunE: func(cmd *cobra.Command, args []string) error {
		return reportMissingPlacement(cmd, t.runFocus(cmd, args[0], session, window, wrap))
	}}
	cmd.Flags().StringVarP(&session, "session", "s", "", "use session SESSION")
	cmd.Flags().StringVarP(&window, "window", "w", "", "use window WINDOW")
	cmd.Flags().BoolVar(&wrap, "wrap", false, "wrap at the edge")
	return cmd
}

func (t *endpoint) runFocus(cmd *cobra.Command, target, session, window string, wrap bool) error {
	// ? The fixture uses session RPCs; the native path attaches before invoking focus.
	id, err := attachSessionForFocus(t, cmd, session)
	if err != nil {
		return err
	}
	lookup := placementLookup{endpoint: t, cmd: cmd, session: id}
	input := map[string]any{"session_id": id}
	method := ""
	switch target {
	case "left", "right", "up", "down":
		method = "session.focus_direction"
		input["direction"] = target
		input["wrap"] = wrap
	case "next", "prev":
		method = "session.focus_next_pane"
		if target == "prev" {
			method = "session.focus_previous_pane"
		}
		input["wrap"] = wrap
	default:
		method, err = resolveFocusTarget(&lookup, target, window, input)
		if err != nil {
			return err
		}
	}
	if window != "" && (method == "session.focus_direction" || method == "session.focus_next_pane" || method == "session.focus_previous_pane") {
		w, err := lookup.window(window)
		if err != nil {
			return err
		}
		if err = t.changePlacement(cmd, "session.focus_window", map[string]any{"session_id": id, "window_id": w.ID}); err != nil {
			return err
		}
	}
	return focusResolvedTarget(t, cmd, method, input)
}

// ? Fixture attachment is scoped to each subsequent session RPC.
func attachSessionForFocus(t *endpoint, cmd *cobra.Command, selector string) (string, error) {
	ids, err := t.listSessionIDs(cmd, selector, false)
	if err != nil {
		return "", err
	}
	return ids[0], nil
}

func focusResolvedTarget(t *endpoint, cmd *cobra.Command, method string, input map[string]any) error {
	return t.changePlacement(cmd, method, input)
}

func resolveFocusTarget(l *placementLookup, target, window string, input map[string]any) (string, error) {
	if err := l.loadWindows(); err != nil {
		return "", err
	}
	blocks, err := l.blockList()
	if err != nil {
		return "", err
	}
	type candidate struct{ ID, Label, Method, Key string }
	var choices []candidate
	var scoped string
	if window != "" {
		w, err := l.window(window)
		if err != nil {
			return "", err
		}
		scoped = w.ID
	}
	for _, b := range blocks {
		if b.WindowID != "" && (scoped == "" || b.WindowID == scoped) {
			choices = append(choices, candidate{b.ID, b.Label, "session.focus_block", "block_id"})
		}
	}
	for _, w := range l.view.Windows {
		choices = append(choices, candidate{w.ID, w.Label, "session.focus_window", "window_id"})
	}
	selectMatch := func(match func(candidate) bool) (string, bool, error) {
		var chosen candidate
		for _, c := range choices {
			if !match(c) {
				continue
			}
			if chosen.ID != "" {
				return "", true, fmt.Errorf("ambiguous focus target %q", target)
			}
			chosen = c
		}
		if chosen.ID == "" {
			return "", false, nil
		}
		input[chosen.Key] = chosen.ID
		return chosen.Method, true, nil
	}
	if method, ok, err := selectMatch(func(c candidate) bool { return target == c.ID }); ok {
		return method, err
	}
	if !strings.Contains(target, ":") {
		if method, ok, err := selectMatch(func(c candidate) bool { return strings.EqualFold(target, c.Label) }); ok {
			return method, err
		}
		if n, err := strconv.Atoi(target); err == nil && n > 0 && n <= len(l.view.Windows) {
			input["window_id"] = l.view.Windows[n-1].ID
			return "session.focus_window", nil
		}
		if len(target) >= 4 {
			if method, ok, err := selectMatch(func(c candidate) bool { return strings.HasSuffix(c.ID, strings.ToLower(target)) }); ok {
				return method, err
			}
		}
	}
	return "", &targetError{kind: "focus", result: targetResult{Query: target, Status: "not_found"}}
}

func (t *endpoint) newWindowFocusCommand() *cobra.Command {
	var session string
	var wrap bool
	cmd := &cobra.Command{Use: "focus [WINDOW|next|prev]", Args: cobra.MaximumNArgs(1), RunE: func(cmd *cobra.Command, args []string) error {
		selector := ""
		if len(args) > 0 {
			selector = args[0]
		}
		return t.runWindowFocus(cmd, session, selector, wrap)
	}}
	cmd.Flags().StringVarP(&session, "session", "s", "", "use session SESSION")
	cmd.Flags().BoolVar(&wrap, "wrap", false, "wrap next and prev at the ends")
	return cmd
}

func (t *endpoint) runWindowFocus(cmd *cobra.Command, session, selector string, wrap bool) error {
	ids, err := t.listSessionIDs(cmd, session, false)
	if err != nil {
		return err
	}
	payload := map[string]any{"session_id": ids[0]}
	switch selector {
	case "next", "prev":
		method := "session.focus_next_window"
		if selector == "prev" {
			method = "session.focus_previous_window"
		}
		payload["wrap"] = wrap
		return t.changePlacement(cmd, method, payload)
	}
	lookup := placementLookup{endpoint: t, cmd: cmd, session: ids[0]}
	window, err := lookup.window(selector)
	if err != nil {
		return err
	}
	payload["window_id"] = window.ID
	return t.changePlacement(cmd, "session.focus_window", payload)
}

func (t *endpoint) newBlockFocusCommand() *cobra.Command {
	var session, window string
	cmd := &cobra.Command{Use: "focus [BLOCK]", Args: cobra.MaximumNArgs(1), RunE: func(cmd *cobra.Command, args []string) error {
		selector := ""
		if len(args) > 0 {
			selector = args[0]
		}
		return t.runBlockFocus(cmd, session, window, selector)
	}}
	cmd.Flags().StringVarP(&session, "session", "s", "", "use session SESSION")
	cmd.Flags().StringVarP(&window, "window", "w", "", "use window WINDOW")
	return cmd
}

func (t *endpoint) runBlockFocus(cmd *cobra.Command, session, window, selector string) error {
	ids, err := t.listSessionIDs(cmd, session, false)
	if err != nil {
		return err
	}
	lookup := placementLookup{endpoint: t, cmd: cmd, session: ids[0]}
	block, err := lookup.block(selector, window)
	if err != nil {
		return err
	}
	return t.changePlacement(cmd, "session.focus_block", map[string]any{"session_id": ids[0], "block_id": block})
}
