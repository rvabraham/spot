package cli

import (
	"context"
	_ "embed"
	"errors"
	"fmt"
	"regexp"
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

var networkHelpTerm = regexp.MustCompile(`^((?: {2}[a-z][a-z-]*| {2,}-[^ ].*?)) {2,}`)

func colorNetworkHelp(help string) string {
	lines := strings.Split(help, "\n")
	for i, line := range lines {
		switch line {
		case "Usage:", "Commands:", "Options:", "Global options:":
			lines[i] = ansi("1", line, true)
		default:
			if match := networkHelpTerm.FindStringSubmatchIndex(line); match != nil {
				start, end := match[2], match[3]
				if !strings.HasPrefix(strings.TrimSpace(line), "-") {
					start += 2
				}
				lines[i] = line[:start] + ansi("36", line[start:end], true) + line[end:]
			}
		}
	}
	return strings.Join(lines, "\n")
}

func ansi(code, text string, enabled bool) string {
	if !enabled {
		return text
	}
	return "\x1b[" + code + "m" + text + "\x1b[0m"
}

func renderNetworkCommandError(cmd *cobra.Command, err error, colored bool) error {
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
				fmt.Fprintf(out, "%s %s.\nOnly an administrator of the server's machine can change its device policy, so ask whoever manages it.\n", ansi("1;31", "Error:", colored), message)
				return withExitStatus(status, err)
			}
		} else {
			message = fmt.Sprintf("stream response %q failed: %s (status=%d code=%s)", "control-1", message, response.Status, response.Code)
		}
	}
	fmt.Fprintf(out, "%s %s\n", ansi("1;31", "Error:", colored), message)
	if status == 2 {
		_, body, _ := strings.Cut(networkHelp[cmd.CommandPath()], "\nUsage:\n")
		usage, _, _ := strings.Cut(body, "\n")
		fmt.Fprintf(out, "\n%s\n%s\n\nRun %s for more information.\n", ansi("1", "Usage:", colored), usage, ansi("36", fmt.Sprintf("%q", cmd.CommandPath()+" --help"), colored))
	}
	return withExitStatus(status, err)
}
