package cli

import (
	"encoding/json"
	"fmt"
	"io"

	"github.com/spf13/cobra"
)

type versionInfo struct {
	Version     string `json:"rex_version"`
	Platform    string `json:"platform"`
	Commit      string `json:"commit,omitempty"`
	Built       string `json:"built_at,omitempty"`
	Dirty       bool   `json:"dirty"`
	Revision    int    `json:"api_revision"`
	MinRevision int    `json:"api_min_revision,omitempty"`
}

func (a *App) newVersionCommand() *cobra.Command {
	var asJSON bool
	cmd := &cobra.Command{Use: "version", Args: cobra.NoArgs, RunE: func(cmd *cobra.Command, _ []string) error {
		info := a.WorldEnv.Version()
		if asJSON {
			return renderVersionJSON(cmd.OutOrStdout(), info)
		}
		return renderVersion(cmd.OutOrStdout(), info)
	}}
	cmd.Flags().BoolVar(&asJSON, "json", false, "write version as JSON")
	return cmd
}

func renderVersion(out io.Writer, info versionInfo) error {
	if _, err := fmt.Fprintf(out, "Spot reconstruction %s\n", info.Version); err != nil {
		return err
	}
	if info.Commit != "" {
		if _, err := fmt.Fprintf(out, "commit: %s\n", info.Commit); err != nil {
			return err
		}
	}
	if info.Built != "" {
		if _, err := fmt.Fprintf(out, "built: %s\n", info.Built); err != nil {
			return err
		}
	}
	_, err := fmt.Fprintf(out, "api: revision %d (supports %d to %d)\n", info.Revision, info.MinRevision, info.Revision)
	return err
}

func renderVersionJSON(out io.Writer, info versionInfo) error {
	return json.NewEncoder(out).Encode(info)
}
