package cli

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"

	"github.com/spf13/cobra"
)

func (a *App) newAppCommand() *cobra.Command {
	return &cobra.Command{
		Use: "app [FOLDER]", Short: "Open the GUI Spot client, if one exists.",
		Args: cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if len(args) != 0 {
				folder, err := filepath.Abs(args[0])
				if err != nil {
					return err
				}
				st, err := os.Stat(folder)
				switch {
				case errors.Is(err, os.ErrNotExist):
					return commandUsageError(cmd, fmt.Errorf("%s does not exist", folder))
				case err != nil:
					return commandUsageError(cmd, err)
				case !st.IsDir():
					return commandUsageError(cmd, fmt.Errorf("%s is not a folder", folder))
				}
				args = []string{folder}
			}
			app := a.WorldEnv.Getenv("SPOT_APP")
			if app != "" {
				if _, err := os.Stat(app); err == nil {
					path, err := filepath.Abs(app)
					if err != nil {
						return err
					}
					proc := exec.Command(path, args...)
					if runtime.GOOS != "windows" {
						if err := detachFixtureServer(proc); err != nil {
							return err
						}
					}
					if err := proc.Start(); err != nil {
						return fmt.Errorf("starting %s: %w", path, err)
					}
					go func() { _ = proc.Wait() }()
					return nil
				}
			}
			return errors.New("no Spot app found: there is no packaged Spot app for this platform yet, so set SPOT_APP to the path of the app to open")
		},
	}
}
