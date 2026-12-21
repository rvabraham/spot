package cli

import (
	"context"
	"errors"
	"io"
	"os"
	"runtime"
	"runtime/debug"
	"sync"

	"github.com/rvabraham/spot/server/internal/buildversion"
	control "github.com/rvabraham/spot/server/internal/server/http"
)

type IO struct {
	Stdin          io.Reader
	Stdout, Stderr io.Writer
}

// ? Version uses fixture build metadata instead of the native version package.
type WorldEnv interface {
	Getenv(string) string
	IsTerminal(io.Writer) bool
	Version() versionInfo
}

type systemWorldEnv struct{}

func (systemWorldEnv) Getenv(key string) string { return os.Getenv(key) }

func (systemWorldEnv) IsTerminal(w io.Writer) bool {
	f, ok := w.(*os.File)
	if !ok {
		return false
	}
	info, err := f.Stat()
	return err == nil && info.Mode()&os.ModeCharDevice != 0
}

func (systemWorldEnv) Version() versionInfo {
	info := versionInfo{Version: buildversion.Or("development"), Platform: runtime.GOOS + "_" + runtime.GOARCH, Revision: control.PreviewRevision}
	if build, ok := debug.ReadBuildInfo(); ok {
		for _, setting := range build.Settings {
			switch setting.Key {
			case "vcs.revision":
				info.Commit = setting.Value
			case "vcs.time":
				info.Built = setting.Value
			case "vcs.modified":
				info.Dirty = setting.Value == "true"
			}
		}
	}
	return info
}

// ? This entry point initializes only the environment and streams supported by the fixture.
type App struct {
	IO             IO
	WorldEnv       WorldEnv
	initializeOnce sync.Once
}

func (a *App) initialize() {
	a.initializeOnce.Do(func() {
		if a.IO.Stdin == nil {
			a.IO.Stdin = os.Stdin
		}
		if a.IO.Stdout == nil {
			a.IO.Stdout = os.Stdout
		}
		if a.IO.Stderr == nil {
			a.IO.Stderr = os.Stderr
		}
		if a.WorldEnv == nil {
			a.WorldEnv = systemWorldEnv{}
		}
	})
}

func (a *App) Run(ctx context.Context, program string, args []string) error {
	a.initialize()
	root := a.newRootCommand()
	root.SetIn(a.IO.Stdin)
	root.SetOut(a.IO.Stdout)
	root.SetErr(a.IO.Stderr)
	root.SetArgs(append([]string{}, ProgramArgs(program, args)...))
	cmd, err := root.ExecuteContextC(ctx)
	var quiet *quietExitError
	if errors.As(err, &quiet) {
		return err
	}
	if cmd != nil && networkHelp[cmd.CommandPath()] != "" && err != nil {
		mode := ColorMode(cmd.Flag("color").Value.String())
		return renderNetworkCommandError(cmd, err, colorEnabled(mode, a.WorldEnv, cmd.ErrOrStderr()))
	}
	return err
}
