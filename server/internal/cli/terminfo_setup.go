package cli

import (
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/spf13/cobra"
)

func newTerminfoSetupCommand() *cobra.Command {
	var entryOnly, dryRun, system, asJSON bool
	cmd := &cobra.Command{Use: "setup", Args: cobra.NoArgs, RunE: func(cmd *cobra.Command, _ []string) error {
		if err := terminfoSetupPlatformError(); err != nil {
			return err
		}
		if system || !entryOnly {
			return errors.New("terminfo setup: the fixture only supports --entry-only without --system")
		}
		return runTerminfoSetup(cmd, dryRun, asJSON)
	}}
	cmd.Flags().BoolVar(&entryOnly, "entry-only", false, "install the entry alone")
	terminfoSetupFlags(cmd, &dryRun, &system, &asJSON, "install the entry and guard for every account")
	return cmd
}

func newTerminfoRemoveCommand() *cobra.Command {
	var dryRun, system, asJSON bool
	cmd := &cobra.Command{Use: "remove", Args: cobra.NoArgs, RunE: func(cmd *cobra.Command, _ []string) error {
		return runTerminfoRemove(cmd, dryRun, system, asJSON)
	}}
	terminfoSetupFlags(cmd, &dryRun, &system, &asJSON, "remove the guard that every account on this machine shares")
	return cmd
}

func terminfoSetupPlatformError() error {
	if runtime.GOOS == "windows" {
		return errors.New("spot terminfo setup and remove are not supported on Windows, where Spot terminals keep TERM=xterm-256color")
	}
	return nil
}

func runTerminfoRemove(cmd *cobra.Command, dryRun, system, asJSON bool) error {
	if err := terminfoSetupPlatformError(); err != nil {
		return err
	}
	// ? Do not modify machine-wide SSH configuration in the fixture.
	if system {
		return errors.New("terminfo remove: machine-wide guard removal is not supported by the fixture")
	}
	result, err := removeAccountGuard(dryRun)
	if err != nil {
		return err
	}
	if asJSON {
		return renderTerminfoSetupJSON(cmd.OutOrStdout(), result)
	}
	return renderTerminfoRemoval(cmd.OutOrStdout(), result)
}

func sshConfigFile(home string) string {
	return filepath.Join(home, ".ssh", "config")
}

// ? Only a simple, single-path user Include and a guard bearing the recovered
// ownership marker are removed. FreeBSD system includes are not handled.
func removeAccountGuard(dryRun bool) (terminfoRemoval, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return terminfoRemoval{}, err
	}
	hosts, err := terminfoHostsPath()
	if err != nil {
		return terminfoRemoval{}, err
	}
	guard := filepath.Join(filepath.Dir(hosts), "ssh_config")
	result := terminfoRemoval{DryRun: dryRun, Path: guard, Status: "absent"}
	info, err := os.Lstat(guard)
	if errors.Is(err, os.ErrNotExist) {
		return result, nil
	}
	if err != nil {
		return result, err
	}
	if !info.Mode().IsRegular() {
		return result, fmt.Errorf("not a regular SSH guard: %s", guard)
	}
	raw, err := os.ReadFile(guard)
	if err != nil {
		return result, err
	}
	if !strings.HasPrefix(string(raw), "# Written by \"spot terminfo setup\". Spot owns this file") {
		return result, fmt.Errorf("refusing to remove an SSH guard not written by Spot: %s", guard)
	}
	config := sshConfigFile(home)
	configInfo, err := os.Lstat(config)
	switch {
	case errors.Is(err, os.ErrNotExist):
	case err != nil:
		return result, err
	case !configInfo.Mode().IsRegular():
		return result, fmt.Errorf("not a regular SSH configuration: %s", config)
	default:
		raw, err := os.ReadFile(config)
		if err != nil {
			return result, err
		}
		lines := strings.SplitAfter(string(raw), "\n")
		var kept strings.Builder
		for _, line := range lines {
			if terminfoIncludeMatches(line, guard) {
				result.Include = config
				continue
			}
			kept.WriteString(line)
		}
		if !dryRun && result.Include != "" {
			stage, err := os.CreateTemp(filepath.Dir(config), ".spot-config-*")
			if err != nil {
				return result, err
			}
			defer os.Remove(stage.Name())
			_, err = stage.WriteString(kept.String())
			if err := errors.Join(err, stage.Close()); err != nil {
				return result, err
			}
			if err := os.Rename(stage.Name(), config); err != nil {
				return result, err
			}
		}
	}
	result.Status = "removed"
	if dryRun {
		result.Status = "would_remove"
		return result, nil
	}
	return result, os.Remove(guard)
}

func terminfoIncludeMatches(line, guard string) bool {
	line = strings.TrimSpace(line)
	i := strings.IndexAny(line, " \t")
	if i < 0 || !strings.EqualFold(line[:i], "include") {
		return false
	}
	value := strings.TrimSpace(line[i:])
	return value == guard || value == fmt.Sprintf("%q", guard)
}

func terminfoSetupFlags(cmd *cobra.Command, dryRun, system, asJSON *bool, systemHelp string) {
	cmd.Flags().BoolVar(dryRun, "dry-run", false, "report what would change without writing anything")
	cmd.Flags().BoolVar(system, "system", false, systemHelp)
	cmd.Flags().BoolVar(asJSON, "json", false, "write the result as JSON")
}

func runTerminfoSetup(cmd *cobra.Command, dryRun, asJSON bool) error {
	directory, status, err := terminfoSetup(cmd, dryRun)
	if err != nil {
		return err
	}
	return reportTerminfoSetup(cmd.OutOrStdout(), directory, status, dryRun, asJSON)
}

// ? Only the account-local entry is supported; the native guard and system paths are separate.
func terminfoSetup(cmd *cobra.Command, dryRun bool) (directory, status string, err error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", "", err
	}
	directory = filepath.Join(home, ".terminfo")
	status = "installed"
	if dryRun {
		status = "would_install"
	} else if err := installTerminfoEntry(cmd, directory); err != nil {
		return "", "", err
	}
	return directory, status, nil
}

// ? The fixture has no SSH guard or verification result to report.
func reportTerminfoSetup(out io.Writer, directory, status string, dryRun, asJSON bool) error {
	if asJSON {
		return renderTerminfoSetupJSON(out, map[string]any{
			"dry_run": dryRun,
			"entry":   map[string]string{"directory": directory, "status": status},
		})
	}
	return renderTerminfoSetup(out, directory, status, dryRun)
}

func installTerminfoEntry(cmd *cobra.Command, directory string) error {
	// ? The fixture compiles the captured source instead of embedding the native compiled entry.
	tic := exec.CommandContext(cmd.Context(), "tic", "-x", "-o", directory, "-")
	tic.Stdin = strings.NewReader(terminfoSource)
	if output, err := tic.CombinedOutput(); err != nil {
		return fmt.Errorf("installing xterm-rex: %w: %s", err, strings.TrimSpace(string(output)))
	}
	return nil
}
