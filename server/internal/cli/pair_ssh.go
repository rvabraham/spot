package cli

import (
	"errors"
	"os"
	"os/exec"
	"strings"

	"github.com/rvabraham/spot/server/internal/sshtunnel"
	"github.com/spf13/cobra"
)

func (t *endpoint) pairOverSSH(cmd *cobra.Command, action string, operands []string, name string, noWait, asJSON bool) error {
	host, options, err := parseServerInstallEndpoint(t.server)
	if err != nil {
		return err
	}
	input := cmd.InOrStdin()
	args := []string{"-T"}
	remote := []string{"spot", "--color", t.color.String(), "pair"}
	if action != "" {
		remote = append(remote, action)
	} else if len(operands) != 0 {
		input = strings.NewReader(operands[0])
		remote = append(remote, "--link-stdin")
	} else if stdin, ok := input.(*os.File); ok && !noWait && !asJSON && (systemWorldEnv{}).IsTerminal(stdin) {
		args[0] = "-t"
	}
	if name != "" {
		remote = append(remote, "--name="+name)
	}
	if noWait {
		remote = append(remote, "--no-wait")
	}
	if asJSON {
		remote = append(remote, "--json")
	}
	if action != "" && len(operands) != 0 {
		remote = append(append(remote, "--"), operands...)
	}
	for _, option := range options {
		args = append(args, "-o", option)
	}
	for i := range remote {
		remote[i] = sshtunnel.QuoteArg(remote[i])
	}
	command := strings.Join(remote, " ")
	if !asJSON && (action == "list" || action == "" && len(operands) == 0) {
		command = "SPOT_PAIR_SSH_SERVER=" + sshtunnel.QuoteArg(t.server) + " " + command
	}
	args = append(args, "--", host, command)
	if err := runSSH(cmd.Context(), input, cmd.OutOrStdout(), cmd.ErrOrStderr(), args); err != nil {
		if cmd.Context().Err() != nil {
			return cmd.Context().Err()
		}
		var exit *exec.ExitError
		if errors.As(err, &exit) && exit.ExitCode() > 0 {
			return &quietExitError{status: exit.ExitCode()}
		}
		return err
	}
	return nil
}
