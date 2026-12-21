package cli

import (
	"encoding/json"
	"fmt"
	"io"
)

// ? Guard and include outcomes are a subset of the native report.
type terminfoRemoval struct {
	DryRun  bool   `json:"dry_run"`
	Path    string `json:"path"`
	Status  string `json:"status"`
	Include string `json:"include,omitempty"`
}

func renderTerminfoSetupJSON(out io.Writer, result any) error {
	return json.NewEncoder(out).Encode(result)
}

func renderTerminfoRemoval(out io.Writer, result terminfoRemoval) error {
	if result.DryRun {
		if _, err := fmt.Fprintln(out, "dry run: nothing below is written"); err != nil {
			return err
		}
	}
	if err := renderTerminfoGuard(out, "ssh guard", result.Path, result.Status); err != nil {
		return err
	}
	if result.Include != "" {
		return renderTerminfoRemovedInclude(out, result.Include)
	}
	return nil
}

func renderTerminfoGuard(out io.Writer, name, path, status string) error {
	if status == "absent" {
		_, err := fmt.Fprintf(out, "there is no %s at %s\n", name, path)
		return err
	}
	_, err := fmt.Fprintf(out, "removed the %s %s\n", name, path)
	return err
}

func renderTerminfoRemovedInclude(out io.Writer, path string) error {
	_, err := fmt.Fprintf(out, "removed the Include line from %s\n", path)
	return err
}

func renderTerminfoSetup(out io.Writer, directory, status string, dryRun bool) error {
	if dryRun {
		if _, err := fmt.Fprintln(out, "dry run: nothing below is written"); err != nil {
			return err
		}
	}
	return renderTerminfoInstall(out, directory, status)
}

func renderTerminfoInstall(out io.Writer, directory, status string) error {
	return renderTerminfoEntry(out, "xterm-rex", directory, status)
}

func renderTerminfoEntry(out io.Writer, entry, directory, status string) error {
	_, err := fmt.Fprintf(out, "%s: %s in %s\n", entry, status, directory)
	return err
}
