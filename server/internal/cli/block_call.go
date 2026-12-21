package cli

import (
	"encoding/json"
	"errors"
	"fmt"

	"github.com/spf13/cobra"
)

func (t *endpoint) newBlockCallCommand() *cobra.Command {
	var scope scopeOptions
	var blockSelector string
	cmd := &cobra.Command{Use: "call METHOD [ARGS]", Args: validateAPICallArgs, RunE: func(cmd *cobra.Command, args []string) error {
		if err := scope.validate(); err != nil {
			return err
		}
		payload, err := readCallArgs(cmd, args[1:])
		if err != nil {
			return err
		}
		if _, err := apiArgs(payload); err != nil {
			return err
		}
		return t.callBlockMethod(cmd, scope, blockSelector, args[0], payload)
	}}
	blockScopeFlags(cmd, &scope)
	cmd.Flags().StringVarP(&blockSelector, "block", "b", "", "use block")
	return cmd
}

func (t *endpoint) callBlockMethod(cmd *cobra.Command, scope scopeOptions, blockSelector, method string, payload json.RawMessage) error {
	ids, err := t.listSessionIDs(cmd, scope.session, false)
	if err != nil {
		return err
	}
	lookup := placementLookup{endpoint: t, cmd: cmd, session: ids[0]}
	id, err := lookup.block(blockSelector, scope.window)
	if err != nil {
		return err
	}
	blocks, err := lookup.blockList()
	if err != nil {
		return err
	}
	for _, block := range blocks {
		if block.ID != id || block.Creator == "" {
			continue
		}
		input := map[string]any{"session_id": ids[0], "block_id": id}
		if payload != nil {
			input["args"] = payload
		}
		data, err := json.Marshal(input)
		if err != nil {
			return err
		}
		// ? The fixture does not keep a native control attachment open during target resolution.
		response, err := t.callAPIMethod(cmd, "", block.Creator+"."+method, data)
		if err != nil {
			return err
		}
		_, err = fmt.Fprintln(cmd.OutOrStdout(), string(response))
		return err
	}
	return errors.New("block creator unavailable")
}
