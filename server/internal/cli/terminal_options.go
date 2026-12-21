package cli

import (
	"errors"
	"fmt"
	"os"

	"github.com/rvabraham/spot/server/blocks/terminal"
	"github.com/spf13/cobra"
)

type terminalOptions struct {
	cwd, shell, host      string
	interactive, keepOpen bool
	env                   []string
}

func terminalFlags(cmd *cobra.Command, o *terminalOptions) {
	cmd.Flags().StringVarP(&o.cwd, "cwd", "c", "", "start in DIR")
	cmd.Flags().StringVar(&o.shell, "shell", "", "use SHELL")
	cmd.Flags().BoolVar(&o.interactive, "interactive", false, "load interactive startup files")
	cmd.Flags().BoolVar(&o.keepOpen, "keep-open", false, "keep the terminal after exit")
	cmd.Flags().StringArrayVar(&o.env, "env", nil, "set or copy a variable")
	cmd.Flags().StringVarP(&o.host, "host", "H", "", "run the block on HOST")
}

// ? The option subset follows the recovered ShellOptions fields.
func (t *endpoint) terminalBlockInput(cmd *cobra.Command, o terminalOptions, command []string, label string) (map[string]any, error) {
	if err := o.validate(command); err != nil {
		return nil, err
	}
	env, err := o.envVars()
	if err != nil {
		return nil, err
	}
	payload := map[string]any{}
	if o.cwd != "" {
		payload["cwd"] = o.cwd
	}
	if o.shell != "" {
		payload["shell"] = o.shell
	}
	if o.interactive {
		payload["interactive"] = true
	}
	if o.keepOpen {
		payload["exit"] = map[string]bool{"on_completion": false}
	}
	if len(command) != 0 {
		payload["command"] = command
		if o.shell != "none" {
			payload["login"] = true
		}
	}
	if len(env) != 0 {
		payload["env"] = env
	}
	block := map[string]any{"flavor": "com.superlogical.terminal.shell"}
	if label != "" {
		block["label"] = label
	}
	if len(payload) != 0 {
		block["options"] = payload
	}
	if o.host != "" {
		id, err := t.serverHostID(cmd, o.host)
		if err != nil {
			return nil, err
		}
		block["host"] = id
	}
	return map[string]any{"block": block}, nil
}

func (o terminalOptions) validate(command []string) error {
	if len(command) > 0 && command[0] == "" {
		return errors.New("command must not be empty")
	}
	if len(command) == 0 && o.shell != "" {
		return errors.New("--shell requires a command after --")
	}
	if o.interactive && (len(command) == 0 || o.shell == "none") {
		return errors.New("--interactive requires a command run through a shell")
	}
	return nil
}

func (o terminalOptions) envVars() (terminal.EnvVars, error) {
	env, err := terminal.ParseEnvVars(o.env, os.LookupEnv)
	if err != nil {
		return nil, fmt.Errorf("--env: %w", err)
	}
	return env, nil
}
