package cli

import (
	"errors"
	"os"
	"os/user"
	"path/filepath"
	"runtime"
	"strconv"

	"github.com/rvabraham/spot/server/internal/loginbroker"
	"github.com/spf13/cobra"
)

func newLoginServerSessionCommand() *cobra.Command {
	var account string
	cmd := &cobra.Command{Use: "login-server-session", Hidden: true, RunE: func(cmd *cobra.Command, args []string) error {
		if _, err := loginServerSessionConfig(cmd, account, args); err != nil {
			return err
		}
		if runtime.GOOS != "linux" {
			return errors.New("login-server sessions require Linux with systemd")
		}
		target, err := user.Lookup(account)
		if err != nil {
			return err
		}
		if target.Uid != strconv.Itoa(os.Geteuid()) || !filepath.IsAbs(target.HomeDir) {
			return errors.New("login-server session must run as the selected OS account")
		}
		state := filepath.Join(target.HomeDir, ".local", "state", "spot-login-server")
		if err := os.MkdirAll(state, 0700); err != nil {
			return err
		}
		run := newServerRunCommand()
		run.SetOut(cmd.OutOrStdout())
		run.SetErr(cmd.ErrOrStderr())
		run.SetArgs(append([]string{"--restore", "--state-dir", state}, args...))
		return run.ExecuteContext(loginbroker.SessionContext(cmd.Context(), account))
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
