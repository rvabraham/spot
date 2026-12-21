package cli

import "github.com/spf13/cobra"

func splitInstallArgs(cmd *cobra.Command, args []string) (operands, serverArgs []string, hasServerArgs bool) {
	n := cmd.ArgsLenAtDash()
	if n < 0 {
		return args, nil, false
	}
	return args[:n], args[n:], true
}
