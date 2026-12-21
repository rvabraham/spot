package cli

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"net/url"
	"runtime"
	"strconv"
	"strings"
	"unicode"

	"github.com/rvabraham/spot/server/internal/install"
	"github.com/spf13/cobra"
)

func serverInstallArgs(cmd *cobra.Command, args []string) error {
	operands, _, hasServerArgs := splitInstallArgs(cmd, args)
	if err := cobra.MaximumNArgs(1)(cmd, operands); err != nil {
		return err
	}
	if cmd.Name() == "uninstall" && hasServerArgs {
		return errors.New("spot server uninstall takes no server flags after --")
	}
	if len(operands) == 0 {
		if runtime.GOOS == "linux" && hasServerArgs {
			return errors.New("On Linux, systemd starts the server, so spot server install does not take server flags. Set them in a drop-in file instead: run \"systemctl --user edit spot.service\" and set ExecStart=. Nothing was changed")
		}
		return nil
	}
	if sessionOnly, _ := cmd.Flags().GetBool("user"); sessionOnly {
		return errors.New("Error: --user cannot be used with an ssh:// endpoint. A server that stops at logout would stop as soon as ssh disconnects, so over ssh the server always starts at boot")
	}
	if hasServerArgs {
		return errors.New("server flags after -- cannot be used with an ssh:// endpoint. On the other machine, set them in a drop-in file for spot.service with \"systemctl --user edit spot.service\"")
	}
	_, _, err := parseServerInstallEndpoint(operands[0])
	return err
}

func parseServerInstallEndpoint(raw string) (string, []string, error) {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.Scheme != "ssh" || u.Hostname() == "" || u.Path != "" || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" {
		return "", nil, fmt.Errorf("%q is not an ssh:// endpoint. Give ssh://[USER@]HOST[:PORT] to set up another machine, or nothing to set up this one", raw)
	}
	host := u.Hostname()
	if u.User != nil {
		if _, hasPassword := u.User.Password(); hasPassword || u.User.Username() == "" || strings.ContainsAny(u.User.Username(), "@:") {
			return "", nil, errors.New("invalid user in SSH endpoint")
		}
		host = u.User.Username() + "@" + host
	}
	if strings.HasPrefix(host, "-") || strings.ContainsFunc(host, func(r rune) bool { return unicode.IsSpace(r) || unicode.IsControl(r) }) {
		return "", nil, errors.New("invalid SSH destination")
	}
	var options []string
	if port := u.Port(); port != "" {
		n, err := strconv.ParseUint(port, 10, 16)
		if err != nil || n == 0 {
			return "", nil, errors.New("invalid port in SSH endpoint")
		}
		options = append(options, "Port="+port)
	}
	return host, options, nil
}

// ? The fixture prompts on the command input, not a dedicated terminal or GUI.
func (t *endpoint) askFunc(cmd *cobra.Command, yes bool) func(string) (bool, error) {
	in := bufio.NewReader(cmd.InOrStdin())
	return func(question string) (bool, error) {
		if yes {
			return true, nil
		}
		if _, err := fmt.Fprint(cmd.ErrOrStderr(), question, " [y/N] "); err != nil {
			return false, err
		}
		answer, err := in.ReadString('\n')
		if err != nil && !errors.Is(err, io.EOF) {
			return false, err
		}
		answer = strings.ToLower(strings.TrimSpace(answer))
		return answer == "y" || answer == "yes", nil
	}
}

func (t *endpoint) remoteInstallOptions(cmd *cobra.Command, opts serverInstallOptions) install.RemoteOptions {
	return install.RemoteOptions{
		Package: opts.pkg, Channel: opts.channel, Ask: t.askFunc(cmd, opts.yes),
		Log: cmd.ErrOrStderr(), Autostart: true,
	}
}

func (t *endpoint) serverInstallSSH(cmd *cobra.Command, operand string, opts serverInstallOptions) error {
	host, sshOptions, err := parseServerInstallEndpoint(operand)
	if err != nil {
		return err
	}
	runner := install.SSHRunner{Options: sshOptions, ReleaseBaseURL: install.ReleaseBaseOverride(), PagesBaseURL: install.PagesBaseOverride()}
	result, err := install.ApplyRemote(cmd.Context(), runner, host, t.remoteInstallOptions(cmd, opts))
	if err != nil {
		return err
	}
	return t.finishServerInstallSSH(cmd, result, opts)
}

func (t *endpoint) finishServerInstallSSH(cmd *cobra.Command, result install.RemoteResult, opts serverInstallOptions) error {
	if opts.jsonOutput {
		// ? The fixture returns the remote result without the native host record.
		return writeServerInstallJSON(cmd.OutOrStdout(), result)
	}
	return renderServerInstallSSH(cmd.OutOrStdout(), result)
}

type serverInstallSSHOutput struct {
	install.RemoteResult
}

func (r serverInstallSSHOutput) Result() (install.Result, error) {
	return r.RemoteResult.Result()
}

func (t *endpoint) serverUninstallSSH(cmd *cobra.Command, operand string, opts serverInstallOptions) error {
	host, sshOptions, err := parseServerInstallEndpoint(operand)
	if err != nil {
		return err
	}
	result, err := install.RemoveRemote(cmd.Context(), install.SSHRunner{Options: sshOptions}, host, t.remoteInstallOptions(cmd, opts))
	if err != nil {
		return err
	}
	if opts.jsonOutput {
		return writeServerInstallJSON(cmd.OutOrStdout(), result)
	}
	if _, err := fmt.Fprintf(cmd.OutOrStdout(), "Uninstalled the Spot service on %s; %s remains installed\n", result.Host, result.Executable); err != nil {
		return err
	}
	report, err := result.Result()
	if err != nil {
		return err
	}
	return renderServerUninstall(cmd.OutOrStdout(), report)
}

func renderServerInstallSSH(out io.Writer, remote install.RemoteResult) error {
	if _, err := fmt.Fprintf(out, "Installed Spot on %s at %s\n", remote.Host, remote.Executable); err != nil {
		return err
	}
	if len(remote.Install) == 0 {
		return renderWarnings(out, remote.Warnings)
	}
	report, err := (serverInstallSSHOutput{remote}).Result()
	if err != nil {
		return err
	}
	if err := renderServerInstall(out, report); err != nil {
		return err
	}
	return renderWarnings(out, remote.Warnings)
}
