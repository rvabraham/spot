package cli

import (
	"context"
	"encoding/json"
	"path/filepath"
	"strings"

	"github.com/spf13/cobra"
	control "github.com/rvabraham/spot/server/internal/server/http"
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
	var client *control.ControlClient
	if socket, ok := strings.CutPrefix(t.server, "unix://"); ok && filepath.IsAbs(socket) {
		client, err = control.OpenUnixControl(ctx, socket)
	} else {
		url, urlErr := t.url("/api/control")
		if urlErr != nil {
			cancel()
			return nil, nil, urlErr
		}
		client, err = control.OpenControl(ctx, url.String(), nil)
	}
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
