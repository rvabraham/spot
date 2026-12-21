package cli

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"runtime"

	"github.com/rvabraham/spot/server/internal/install"
	"github.com/spf13/cobra"
)

type serverInstallOptions struct {
	user, jsonOutput, pkg bool
	channel, label        string
	yes                   bool
}

func serverInstallFlags(cmd *cobra.Command, opts *serverInstallOptions) {
	cmd.Flags().BoolVar(&opts.user, "user", false, "run the service only while signed in")
	cmd.Flags().BoolVar(&opts.jsonOutput, "json", false, "output the result as JSON")
	cmd.Flags().BoolVar(&opts.yes, "yes", false, "confirm the remote change")
}

func (t *endpoint) newServerInstallCommand() *cobra.Command {
	var opts serverInstallOptions
	cmd := &cobra.Command{Use: "install [ssh://[USER@]HOST[:PORT]] [-- SERVER-FLAG...]", Args: serverInstallArgs, RunE: func(cmd *cobra.Command, args []string) error {
		operands, _, serverArgs := splitInstallArgs(cmd, args)
		if serverArgs {
			return errors.New("configure Spot's systemd service with a drop-in instead of server flags after --")
		}
		return t.serverInstall(cmd, operands, opts)
	}}
	serverInstallFlags(cmd, &opts)
	cmd.Flags().BoolVar(&opts.pkg, "package", false, "install the package for the machine")
	cmd.Flags().StringVar(&opts.label, "label", "", "record the remote machine under LABEL")
	cmd.Flags().StringVar(&opts.channel, "channel", "", "install from stable, preview, or snapshot")
	return cmd
}

func (t *endpoint) newServerUninstallCommand() *cobra.Command {
	var opts serverInstallOptions
	cmd := &cobra.Command{Use: "uninstall [ssh://[USER@]HOST[:PORT]]", Args: serverInstallArgs, RunE: func(cmd *cobra.Command, args []string) error {
		return t.serverUninstall(cmd, args, opts)
	}}
	serverInstallFlags(cmd, &opts)
	return cmd
}

func (t *endpoint) serverInstall(cmd *cobra.Command, operands []string, opts serverInstallOptions) error {
	if len(operands) == 0 {
		if err := remoteOnlyFlag(cmd, "label", "channel", "package"); err != nil {
			return err
		}
		if runtime.GOOS != "linux" {
			return &install.UnsupportedError{OS: runtime.GOOS}
		}
		report, err := install.InstallSystemdUser(cmd.Context(), opts.user)
		if err != nil {
			return err
		}
		if opts.jsonOutput {
			return writeServerInstallJSON(cmd.OutOrStdout(), report)
		}
		return renderServerInstall(cmd.OutOrStdout(), report)
	}
	if cmd.Flags().Changed("label") {
		return errors.New("fixture server install over SSH does not support --label")
	}
	switch opts.channel {
	case "", "stable", "preview", "snapshot":
	default:
		return fmt.Errorf("unknown release channel %q", opts.channel)
	}
	return t.serverInstallSSH(cmd, operands[0], opts)
}

func remoteOnlyFlag(cmd *cobra.Command, flags ...string) error {
	for _, flag := range flags {
		if cmd.Flags().Changed(flag) {
			return fmt.Errorf("--%s requires an ssh:// endpoint", flag)
		}
	}
	return nil
}

func (t *endpoint) serverUninstall(cmd *cobra.Command, operands []string, opts serverInstallOptions) error {
	if len(operands) == 0 {
		if runtime.GOOS != "linux" {
			return &install.UnsupportedError{OS: runtime.GOOS}
		}
		report, err := install.RemoveSystemdUser(cmd.Context())
		if err != nil {
			return err
		}
		if opts.jsonOutput {
			return writeServerInstallJSON(cmd.OutOrStdout(), report)
		}
		return renderServerUninstall(cmd.OutOrStdout(), report)
	}
	return t.serverUninstallSSH(cmd, operands[0], opts)
}

func localInstallUnsupported() error {
	if runtime.GOOS == "darwin" {
		return errors.New(`Run "spot server start" for a server that runs until the machine restarts. spot server install, which starts one at boot, is not supported on macOS yet`)
	}
	return &install.UnsupportedError{OS: runtime.GOOS}
}

func writeServerInstallJSON(out io.Writer, result any) error {
	encoder := json.NewEncoder(out)
	encoder.SetIndent("", "  ")
	return encoder.Encode(result)
}

// ? Report the outcome fields available in the reconstructed installer.
func renderServerInstall(out io.Writer, result install.Result) error {
	if result.RunValue != nil {
		if err := renderServerInstallRunKey(out, *result.RunValue); err != nil {
			return err
		}
	}
	if result.Service != nil {
		if err := renderServerInstallService(out, *result.Service); err != nil {
			return err
		}
	}
	for _, path := range result.Written {
		if _, err := fmt.Fprintf(out, "Wrote %s\n", path); err != nil {
			return err
		}
	}
	if result.Socket == "started" {
		if _, err := fmt.Fprintln(out, "spot.socket is listening; the server starts on the first connection."); err != nil {
			return err
		}
	}
	if result.Linger != "" {
		if _, err := fmt.Fprintf(out, "Lingering: %s %s\n", result.Linger, result.LingerReason); err != nil {
			return err
		}
	}
	if result.Server != "" {
		_, err := fmt.Fprintf(out, "Server: %s %s\n", result.Server, result.ServerReason)
		return err
	}
	return nil
}

func renderServerInstallRunKey(out io.Writer, value install.RunValue) error {
	_, err := fmt.Fprintf(out, "Run key: %s (%s)\n", value.Name, value.Key)
	return err
}

func renderServerInstallService(out io.Writer, service install.WindowsService) error {
	_, err := fmt.Fprintf(out, "Service: %s (%s)\n", service.Name, service.Account)
	return err
}

func renderServerUninstall(out io.Writer, result install.RemoveResult) error {
	if result.RunValue != nil {
		if err := renderServerUninstallRunKey(out, *result.RunValue); err != nil {
			return err
		}
	}
	if result.Service != nil {
		if err := renderServerUninstallService(out, *result.Service); err != nil {
			return err
		}
	}
	for _, path := range result.Removed {
		if _, err := fmt.Fprintf(out, "Removed %s\n", path); err != nil {
			return err
		}
	}
	for _, path := range result.Kept {
		if _, err := fmt.Fprintf(out, "Kept %s\n", path); err != nil {
			return err
		}
	}
	return nil
}

func renderServerUninstallRunKey(out io.Writer, value install.RunValue) error {
	_, err := fmt.Fprintf(out, "Removed run key: %s (%s)\n", value.Name, value.Key)
	return err
}

func renderServerUninstallService(out io.Writer, service install.WindowsService) error {
	_, err := fmt.Fprintf(out, "Removed service: %s\n", service.Name)
	return err
}
