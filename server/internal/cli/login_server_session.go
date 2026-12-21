package cli

import (
	"errors"

	"github.com/spf13/cobra"
)

func newLoginServerSessionCommand() *cobra.Command {
	var account string
	cmd := &cobra.Command{Use: "login-server-session", Hidden: true, RunE: func(cmd *cobra.Command, args []string) error {
		if _, err := loginServerSessionConfig(cmd, account, args); err != nil {
			return err
		}
		// ? A validated launch request cannot open a native PAM session.
		return errors.New("login server sessions are not supported by the fixture")
	}}
	cmd.Flags().StringVar(&account, "account", "", "launch for ACCOUNT")
	return cmd
}

func loginServerSessionConfig(cmd *cobra.Command, account string, args []string) ([]string, error) {
	if account == "" {
		return nil, errors.New("--account is required")
	}
	if cmd.ArgsLenAtDash() != 0 || len(args) == 0 {
		return nil, errors.New("account server arguments must follow -- and must not be empty")
	}
	return args, nil
}
