package cli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"

	"github.com/spf13/cobra"
)

func runSSH(ctx context.Context, input io.Reader, out, diagnostic io.Writer, args []string) error {
	ssh := exec.CommandContext(ctx, "ssh", args...)
	ssh.Stdin, ssh.Stdout, ssh.Stderr = input, out, diagnostic
	return ssh.Run()
}

func newTerminfoHostCommand() *cobra.Command {
	cmd := &cobra.Command{Use: "host", RunE: func(cmd *cobra.Command, _ []string) error { return cmd.Help() }}
	cmd.AddCommand(newTerminfoHostInstallCommand(), newTerminfoHostForgetCommand(), newTerminfoHostListCommand())
	return cmd
}

func newTerminfoHostInstallCommand() *cobra.Command {
	return &cobra.Command{Use: "install DESTINATION [-- SSH_OPTIONS...]", RunE: func(cmd *cobra.Command, args []string) error {
		destination, opts, err := splitSSHArgs(cmd, args)
		if err != nil {
			return err
		}
		return runTerminfoHostInstall(cmd, destination, opts)
	}}
}

func splitSSHArgs(cmd *cobra.Command, args []string) (string, []string, error) {
	n := cmd.ArgsLenAtDash()
	if n == -1 {
		n = len(args)
	}
	if n != 1 {
		return "", nil, errors.New("expected one SSH destination before --")
	}
	return args[0], args[n:], nil
}

// ? Record the supplied spelling; interpreting the user's effective OpenSSH
// configuration and checking TERM downgrade are not implemented in the fixture.
func runTerminfoHostInstall(cmd *cobra.Command, destination string, opts []string) error {
	host := destination
	if strings.HasPrefix(destination, "ssh://") {
		var err error
		var endpointOptions []string
		destination, endpointOptions, err = parseServerInstallEndpoint(destination)
		if err != nil {
			return err
		}
		merged := make([]string, 0, len(opts)+2*len(endpointOptions))
		for _, option := range endpointOptions {
			merged = append(merged, "-o", option)
		}
		opts = append(merged, opts...)
	}
	if _, rest, ok := strings.Cut(destination, "@"); ok {
		host = rest
	} else {
		host = destination
	}
	if !validTerminfoHost(host) || strings.HasPrefix(destination, "-") || strings.ContainsAny(destination, "\x00\t\r\n ") {
		return errors.New("invalid SSH destination")
	}
	path, err := terminfoHostsPath()
	if err != nil {
		return err
	}
	if err := installEntryOverSSH(cmd, destination, opts); err != nil {
		return err
	}
	if err := recordInstalledHost(path, host); err != nil {
		return err
	}
	_, err = fmt.Fprintf(cmd.OutOrStdout(), "Installed xterm-rex on %s\n", host)
	return err
}

func installEntryOverSSH(cmd *cobra.Command, destination string, opts []string) error {
	var result strings.Builder
	if err := runSSH(cmd.Context(), strings.NewReader(terminfoSource), &result, cmd.ErrOrStderr(), sshInstallArgs(destination, opts)); err != nil {
		if isCommandNotFound(err) {
			return fmt.Errorf("installing xterm-rex: ssh is unavailable: %w", err)
		}
		return fmt.Errorf("installing xterm-rex over ssh: %w", err)
	}
	for _, line := range strings.Split(result.String(), "\n") {
		if strings.TrimSpace(line) == "rex-terminfo-installed" {
			return nil
		}
	}
	return errors.New("remote tic did not confirm installation")
}

func isCommandNotFound(err error) bool { return errors.Is(err, exec.ErrNotFound) }

func sshInstallArgs(destination string, opts []string) []string {
	args := append([]string{"-T", "-o", "ControlMaster=no", "-o", "ControlPath=none"}, opts...)
	return append(args, "--", destination, `sh -c 'mkdir -p "$HOME/.terminfo" || exit; out=$(tic -x -o "$HOME/.terminfo" - 2>&1) || { status=$?; printf "%s\n" "$out" >&2; exit $status; }; echo rex-terminfo-installed'`)
}

func validTerminfoHost(host string) bool {
	return host != "" && !strings.ContainsAny(host, "\x00\r\n\t /\\#*?!")
}

func terminfoHostsPath() (string, error) {
	config := os.Getenv("XDG_CONFIG_HOME")
	if config == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", err
		}
		config = filepath.Join(home, ".config")
	}
	return filepath.Join(config, "spot", "terminfo-hosts"), nil
}

func readTerminfoHosts(path string) ([]string, error) {
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return []string{}, nil
	}
	if err != nil {
		return nil, err
	}
	hosts := []string{}
	for _, line := range strings.Split(string(data), "\n") {
		line = strings.TrimSpace(line)
		if line != "" && !strings.HasPrefix(line, "#") {
			hosts = append(hosts, line)
		}
	}
	return hosts, nil
}

// ? Fixture edits preserve host order but do not preserve comments in the hosts file.
func writeTerminfoHosts(path string, hosts []string) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	stage, err := os.CreateTemp(dir, ".spot-hosts-*")
	if err != nil {
		return err
	}
	defer os.Remove(stage.Name())
	for _, host := range hosts {
		if _, err := fmt.Fprintln(stage, host); err != nil {
			stage.Close()
			return err
		}
	}
	if err := stage.Close(); err != nil {
		return err
	}
	return os.Rename(stage.Name(), path)
}

func recordInstalledHost(path, host string) error {
	hosts, err := readTerminfoHosts(path)
	if err != nil {
		return err
	}
	if slices.ContainsFunc(hosts, func(h string) bool { return strings.EqualFold(h, host) }) {
		return nil
	}
	return writeTerminfoHosts(path, append(hosts, host))
}

func newTerminfoHostForgetCommand() *cobra.Command {
	return &cobra.Command{Use: "forget HOST", Args: cobra.ExactArgs(1), RunE: func(cmd *cobra.Command, args []string) error {
		path, err := terminfoHostsPath()
		if err != nil {
			return err
		}
		hosts, err := readTerminfoHosts(path)
		if err != nil {
			return err
		}
		before := len(hosts)
		hosts = slices.DeleteFunc(hosts, func(host string) bool { return strings.EqualFold(host, args[0]) })
		if before != len(hosts) {
			if err := writeTerminfoHosts(path, hosts); err != nil {
				return err
			}
		}
		_, err = fmt.Fprintf(cmd.OutOrStdout(), "Forgot %s\n", args[0])
		return err
	}}
}

func newTerminfoHostListCommand() *cobra.Command {
	var asJSON bool
	cmd := &cobra.Command{Use: "ls", Aliases: []string{"list"}, Args: cobra.NoArgs, RunE: func(cmd *cobra.Command, _ []string) error {
		path, err := terminfoHostsPath()
		if err != nil {
			return err
		}
		hosts, err := readTerminfoHosts(path)
		if err != nil {
			return err
		}
		if asJSON {
			return json.NewEncoder(cmd.OutOrStdout()).Encode(hosts)
		}
		for _, host := range hosts {
			if _, err := fmt.Fprintln(cmd.OutOrStdout(), host); err != nil {
				return err
			}
		}
		return nil
	}}
	cmd.Flags().BoolVar(&asJSON, "json", false, "output the list as JSON")
	return cmd
}
