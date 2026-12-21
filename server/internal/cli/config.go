package cli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/rvabraham/spot/server/internal/script/lualib"
	control "github.com/rvabraham/spot/server/internal/server/http"
	"github.com/spf13/cobra"
)

func (t *endpoint) newConfigCommand() *cobra.Command {
	cmd := &cobra.Command{Use: "config", RunE: func(cmd *cobra.Command, _ []string) error { return cmd.Help() }}
	cmd.AddCommand(newConfigCheckCommand(), t.newConfigReloadCommand())
	return cmd
}

func newConfigCheckCommand() *cobra.Command {
	var asJSON bool
	cmd := &cobra.Command{Use: "check [PATH]", Args: cobra.MaximumNArgs(1), RunE: func(cmd *cobra.Command, args []string) error {
		path, err := configCheckPath(args)
		if err != nil {
			return err
		}
		return configCheck(cmd.Context(), cmd.OutOrStdout(), path, asJSON)
	}}
	cmd.Flags().BoolVar(&asJSON, "json", false, "write the result as JSON")
	return cmd
}

func configCheckPath(args []string) (string, error) {
	if len(args) == 1 {
		return filepath.Abs(args[0])
	}
	return (serverRunOptions{}).resolvedConfigPath()
}

type configCheckDiagnostic struct {
	Severity string `json:"severity"`
	Source   string `json:"source,omitempty"`
	Message  string `json:"message"`
}

type configCheckPlugin struct {
	Name    string `json:"name"`
	Program string `json:"program"`
	Enabled bool   `json:"enabled"`
	Source  string `json:"source"`
}

type configCheckReport struct {
	Path        string                  `json:"path"`
	Exists      bool                    `json:"exists"`
	Bindings    int                     `json:"bindings"`
	Plugins     []configCheckPlugin     `json:"plugins"`
	Diagnostics []configCheckDiagnostic `json:"diagnostics"`
}

func configCheck(ctx context.Context, out io.Writer, path string, asJSON bool) error {
	report := configCheckReport{Path: path, Plugins: []configCheckPlugin{}, Diagnostics: []configCheckDiagnostic{}}
	src, err := os.ReadFile(path)
	if err == nil {
		report.Exists = true
		engine := lualib.New(nil)
		defer engine.Close()
		loadCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
		defer cancel()
		err = engine.ReloadScripts(loadCtx, []lualib.Script{{Name: path, Source: string(src)}})
		report.Bindings = engine.BindingCount()
		plugins, diagnostics := engine.Plugins()
		for _, p := range plugins {
			report.Plugins = append(report.Plugins, configCheckPlugin{p.Name, p.Command[0], p.Enabled, filepath.Base(p.Source)})
		}
		for _, d := range diagnostics {
			report.Diagnostics = append(report.Diagnostics, configCheckDiagnostic{Severity: "warning", Source: filepath.Base(d.Source), Message: d.Message})
		}
	} else if errors.Is(err, os.ErrNotExist) {
		err = nil
	}
	if err != nil {
		report.Diagnostics = append(report.Diagnostics, configCheckDiagnostic{Severity: "error", Message: err.Error()})
	}
	if asJSON {
		if err := renderConfigCheckJSON(out, report); err != nil {
			return err
		}
	} else if err := renderConfigCheck(out, report); err != nil {
		return err
	}
	return err
}

// ? The fixture reports only the settings it can load.
func renderConfigCheckJSON(out io.Writer, report configCheckReport) error {
	return json.NewEncoder(out).Encode(report)
}

func renderConfigCheck(out io.Writer, report configCheckReport) error {
	if err := renderConfigSettings(out, report); err != nil {
		return err
	}
	return renderConfigDiagnostics(out, report.Diagnostics)
}

// ? The fixture reports the loaded binding count rather than the full settings tree.
func renderConfigSettings(out io.Writer, report configCheckReport) error {
	if _, err := fmt.Fprintf(out, "Config: %s\nExists: %t\nBindings: %d\n", report.Path, report.Exists, report.Bindings); err != nil {
		return err
	}
	return nil
}

func renderConfigDiagnostics(out io.Writer, diagnostics []configCheckDiagnostic) error {
	for _, item := range diagnostics {
		if _, err := fmt.Fprintf(out, "%s: %s\n", item.Severity, item.Message); err != nil {
			return err
		}
	}
	return nil
}

func (t *endpoint) newConfigReloadCommand() *cobra.Command {
	var asJSON bool
	cmd := &cobra.Command{Use: "reload", Args: cobra.NoArgs, RunE: func(cmd *cobra.Command, _ []string) error {
		return t.configReload(cmd, asJSON)
	}}
	cmd.Flags().BoolVar(&asJSON, "json", false, "write the result as JSON")
	return cmd
}

func (t *endpoint) configReload(cmd *cobra.Command, asJSON bool) error {
	endpoint := t.server
	if endpoint == "" {
		endpoint = os.Getenv("SPOT_SERVER")
	}
	socket, ok := strings.CutPrefix(endpoint, "unix://")
	if !ok || !filepath.IsAbs(socket) {
		return errors.New("config reload requires an explicit local unix:// socket")
	}
	ctx, cancel := context.WithTimeout(cmd.Context(), t.timeout)
	defer cancel()
	raw, err := control.CallUnix(ctx, socket, "server.config_reload", nil)
	if err != nil {
		return err
	}
	var report struct {
		Generation  uint64                  `json:"generation"`
		Diagnostics []configCheckDiagnostic `json:"diagnostics"`
	}
	if err := json.Unmarshal(raw, &report); err != nil {
		return err
	}
	out := cmd.OutOrStdout()
	if asJSON {
		_, err = fmt.Fprintln(out, string(raw))
	} else {
		err = renderConfigReload(out, report.Generation, report.Diagnostics)
	}
	if err != nil {
		return err
	}
	for _, diagnostic := range report.Diagnostics {
		if diagnostic.Severity == "error" {
			return errors.New("config reload reported errors")
		}
	}
	return nil
}

func renderConfigReload(out io.Writer, generation uint64, diagnostics []configCheckDiagnostic) error {
	if _, err := fmt.Fprintf(out, "Generation: %d\n", generation); err != nil {
		return err
	}
	return renderConfigDiagnostics(out, diagnostics)
}
