package cli

import (
	"context"
	_ "embed"
	"errors"
	"fmt"
	"strings"

	wire "github.com/rvabraham/spot/server/internal/netapi/control"
	"github.com/spf13/cobra"
)

//go:embed network-help.txt
var networkHelpText string

var networkHelp = parseNetworkHelp(networkHelpText)

func parseNetworkHelp(text string) map[string]string {
	result := make(map[string]string)
	for _, section := range strings.Split(text, "@@@ ")[1:] {
		name, body, ok := strings.Cut(section, "\n")
		if ok {
			result[name] = strings.TrimSpace(body)
		}
	}
	return result
}

func addNetworkUsageErrors(cmd *cobra.Command) {
	if args := cmd.Args; args != nil {
		cmd.Args = func(cmd *cobra.Command, values []string) error {
			return withExitStatus(2, args(cmd, values))
		}
	}
	cmd.SetFlagErrorFunc(func(_ *cobra.Command, err error) error { return withExitStatus(2, err) })
	for _, child := range cmd.Commands() {
		addNetworkUsageErrors(child)
	}
}

func renderNetworkCommandError(cmd *cobra.Command, err error) error {
	if errors.Is(err, context.Canceled) {
		return err
	}
	status, message := ExitStatus(err), err.Error()
	out := cmd.ErrOrStderr()
	var response *wire.ResponseError
	if errors.As(err, &response) {
		if strings.HasPrefix(cmd.CommandPath(), "spot pair") {
			message = strings.TrimPrefix(message, response.Code+": ")
			if response.Code == "not_found" {
				status = 3
			}
			if response.Code == "forbidden" && strings.HasPrefix(message, "pairing is turned off ") {
				fmt.Fprintf(out, "Error: %s.\nOnly an administrator of the server's machine can change its device policy, so ask whoever manages it.\n", message)
				return withExitStatus(status, err)
			}
		} else {
			message = fmt.Sprintf("stream response %q failed: %s (status=%d code=%s)", "control-1", message, response.Status, response.Code)
		}
	}
	fmt.Fprintf(out, "Error: %s\n", message)
	if status == 2 {
		_, body, _ := strings.Cut(networkHelp[cmd.CommandPath()], "\nUsage:\n")
		usage, _, _ := strings.Cut(body, "\n")
		fmt.Fprintf(out, "\nUsage:\n%s\n\nRun %q for more information.\n", usage, cmd.CommandPath()+" --help")
	}
	return withExitStatus(status, err)
}
