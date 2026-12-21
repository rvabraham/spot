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
		operands, _, _ := splitInstallArgs(cmd, args)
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
		result, err := install.InstallSystemdUser(cmd.Context(), opts.user, cmd.ErrOrStderr())
		if err != nil {
			return err
		}
		out := cmd.OutOrStdout()
		if opts.jsonOutput {
			return writeServerInstallJSON(out, systemdInstallOutput{
				result.Units, result.UnitDir, result.Executable, result.Written, result.Socket, result.Linger, result.LingerReason,
			})
		}
		return renderSystemdInstall(out, result)
	}
	if opts.user || cmd.Flags().Changed("label") {
		// ? The remote installer does not expose service-lifetime or host-registration controls.
		return errors.New("fixture server install over SSH does not support --user or --label")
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
		result, err := install.UninstallSystemdUser(cmd.Context(), cmd.ErrOrStderr())
		if err != nil {
			return err
		}
		out := cmd.OutOrStdout()
		if opts.jsonOutput {
			return writeServerInstallJSON(out, systemdRemoveOutput{result.Disabled, result.Removed, result.LingerOn})
		}
		return renderServerUninstall(out, result)
	}
	return t.serverUninstallSSH(cmd, operands[0], opts)
}

type systemdInstallOutput struct {
	Units        install.UnitSource  `json:"units"`
	UnitDir      string              `json:"unit_dir"`
	Executable   string              `json:"executable"`
	Written      []string            `json:"written,omitempty"`
	Socket       install.SocketState `json:"socket"`
	Linger       install.LingerState `json:"linger"`
	LingerReason string              `json:"linger_reason,omitempty"`
}

type systemdRemoveOutput struct {
	Disabled bool     `json:"disabled"`
	Removed  []string `json:"removed,omitempty"`
	LingerOn bool     `json:"linger_on,omitempty"`
}

func renderSystemdInstall(out io.Writer, result install.Result) error {
	if _, err := fmt.Fprintf(out, "Wrote spot.service and spot.socket to %s, to run %s.\nspot.socket is listening. Your server starts the first time a spot command connects.\n", result.UnitDir, result.Executable); err != nil {
		return err
	}
	switch result.Linger {
	case "enabled", "already_on":
		_, err := fmt.Fprintln(out, "Lingering is on for your account, so the server starts at boot and keeps running while you are logged out.")
		return err
	case "failed":
		_, err := fmt.Fprintf(out, "Could not turn on lingering: %s\n", result.LingerReason)
		return err
	default:
		return nil
	}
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
