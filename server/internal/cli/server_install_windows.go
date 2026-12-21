package cli

import (
	"errors"
	"fmt"
	"os"

	"github.com/rvabraham/spot/server/internal/install"
	"github.com/spf13/cobra"
	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

const spotRunKey = `Software\Microsoft\Windows\CurrentVersion\Run`
const spotRunName = "Spot Server"

func localServerInstall(cmd *cobra.Command, args []string, opts serverInstallOptions) error {
	if !opts.user {
		return errors.New("Windows Service installation is not supported; use --user for login startup")
	}
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	line, err := serverRunKeyCommand(exe, args)
	if err != nil {
		return err
	}
	key, _, err := registry.CreateKey(registry.CURRENT_USER, spotRunKey, registry.QUERY_VALUE|registry.SET_VALUE)
	if err != nil {
		return err
	}
	defer key.Close()
	value, err := writeServerRunKey(key, line)
	if err != nil {
		return err
	}
	result := install.Result{Manager: "windows", Executable: exe, RunValue: &value}
	if opts.jsonOutput {
		return writeServerInstallJSON(cmd.OutOrStdout(), result)
	}
	return renderServerInstall(cmd.OutOrStdout(), result)
}

func serverRunKeyCommand(exe string, args []string) (string, error) {
	start := (&endpoint{}).newServerStartCommand()
	if err := start.ParseFlags(args); err != nil {
		return "", fmt.Errorf("invalid server flags after --: %w", err)
	}
	if start.Flags().NArg() != 0 {
		return "", errors.New("unexpected arguments after --")
	}
	if start.Flags().Changed("socket-mode") {
		return "", errors.New("--socket-mode is not available on Windows")
	}
	return windows.ComposeCommandLine(append([]string{exe, "server", "start"}, args...)), nil
}

func writeServerRunKey(key registry.Key, line string) (install.RunValue, error) {
	old, _, err := key.GetStringValue(spotRunName)
	if err != nil && !errors.Is(err, registry.ErrNotExist) {
		return install.RunValue{}, err
	}
	value := install.RunValue{Key: `HKCU\` + spotRunKey, Name: spotRunName, Command: line, Changed: old != line}
	if value.Changed {
		err = key.SetStringValue(spotRunName, line)
	}
	return value, err
}

func localServerUninstall(cmd *cobra.Command, opts serverInstallOptions) error {
	key, err := registry.OpenKey(registry.CURRENT_USER, spotRunKey, registry.QUERY_VALUE|registry.SET_VALUE)
	var value *install.RunValue
	if err == nil {
		defer key.Close()
		value, err = deleteServerRunKey(key)
	}
	if err != nil && !errors.Is(err, registry.ErrNotExist) {
		return err
	}
	result := install.RemoveResult{Manager: "windows", RunValue: value}
	if opts.jsonOutput {
		return writeServerInstallJSON(cmd.OutOrStdout(), result)
	}
	return renderServerUninstall(cmd.OutOrStdout(), result)
}

func deleteServerRunKey(key registry.Key) (*install.RunValue, error) {
	line, _, err := key.GetStringValue(spotRunName)
	if errors.Is(err, registry.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if err := key.DeleteValue(spotRunName); err != nil {
		return nil, err
	}
	return &install.RunValue{Key: `HKCU\` + spotRunKey, Name: spotRunName, Command: line, Changed: true}, nil
}
