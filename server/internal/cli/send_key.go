package cli

import (
	"fmt"

	"github.com/rvabraham/spot/server/blocks/terminal"
	"github.com/spf13/cobra"
)

type sendKey = terminal.KeyInput

func (t *endpoint) newBlockSendKeyCommand() *cobra.Command {
	var sel blockSelection
	var action string
	cmd := &cobra.Command{Use: "send-key KEY...", Args: cobra.MinimumNArgs(1), RunE: func(cmd *cobra.Command, args []string) error {
		actions, err := parseSendKeyAction(action)
		if err != nil {
			return err
		}
		keys := make([]sendKey, 0, len(args))
		for _, arg := range args {
			key, err := terminal.ParseKeyInput(arg)
			if err != nil {
				return err
			}
			keys = append(keys, key)
		}
		call, done, err := sel.terminalCall(t, cmd)
		if err != nil {
			return err
		}
		defer done()
		return blockSendKeys(call, keys, actions)
	}}
	sel.flags(cmd)
	cmd.Flags().StringVar(&action, "action", "", "send one action: press, release or repeat")
	return cmd
}

func parseSendKeyAction(value string) ([]string, error) {
	switch value {
	case "":
		return []string{"press", "release"}, nil
	case "press", "release", "repeat":
		return []string{value}, nil
	default:
		return nil, fmt.Errorf("invalid key action %q", value)
	}
}

func blockSendKeys(call func(string, any, any) error, keys []sendKey, actions []string) error {
	for _, key := range keys {
		for _, action := range actions {
			key.Action = action
			if err := sendKeyEvent(call, key); err != nil {
				return err
			}
		}
	}
	return nil
}

func sendKeyEvent(call func(string, any, any) error, key sendKey) error {
	return call("block.event", map[string]any{"type": "key", "payload": key}, nil)
}
