package cli

import (
	"context"
	"encoding/json"

	"github.com/spf13/cobra"
)

type blockSelection struct{ session, window, block string }

func (s *blockSelection) flags(cmd *cobra.Command) {
	cmd.Flags().StringVarP(&s.session, "session", "s", "", "use session SESSION")
	cmd.Flags().StringVarP(&s.window, "window", "w", "", "use window WINDOW")
	cmd.Flags().StringVarP(&s.block, "block", "b", "", "use block BLOCK")
}

func (s blockSelection) terminalCall(t *endpoint, cmd *cobra.Command) (func(string, any, any) error, func(), error) {
	ids, err := t.listSessionIDs(cmd, s.session, false)
	if err != nil {
		return nil, nil, err
	}
	lookup := placementLookup{endpoint: t, cmd: cmd, session: ids[0]}
	id, err := lookup.block(s.block, s.window)
	if err != nil {
		return nil, nil, err
	}
	ctx, cancel := context.WithTimeout(cmd.Context(), t.timeout)
	client, err := t.openControl(ctx)
	if err != nil {
		cancel()
		return nil, nil, err
	}
	cleanup := func() { _ = client.Close(); cancel() }
	attach, _ := json.Marshal(map[string]string{"session_id": ids[0]})
	if _, err := client.Call(ctx, "session.attach", attach); err != nil {
		cleanup()
		return nil, nil, err
	}
	return func(method string, args, out any) error {
		fields := map[string]any{"session_id": ids[0], "block_id": id}
		if method == "block.event" {
			fields["event"] = args
		} else {
			fields["args"] = args
			method = "com.superlogical.terminal." + method
		}
		params, err := json.Marshal(fields)
		if err != nil {
			return err
		}
		raw, err := client.Call(ctx, method, params)
		if err != nil {
			return err
		}
		if out != nil {
			return json.Unmarshal(raw, out)
		}
		return nil
	}, cleanup, nil
}
