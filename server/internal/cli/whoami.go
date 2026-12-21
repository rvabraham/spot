package cli

import (
	"encoding/json"
	"fmt"
	"io"
	"os"

	"github.com/spf13/cobra"
)

type whoamiReport struct {
	Principal principalReport `json:"principal"`
	Account   string          `json:"account,omitempty"`
	Server    json.RawMessage `json:"server"`
	Endpoint  string          `json:"endpoint"`
	Location  whoamiPosition  `json:"location"`
}

type principalReport struct {
	Kind       string   `json:"kind"`
	Transport  string   `json:"transport"`
	Display    string   `json:"display"`
	RemoteAddr string   `json:"remote_addr,omitempty"`
	UID        *int     `json:"uid,omitempty"`
	GID        *int     `json:"gid,omitempty"`
	PID        *int     `json:"pid,omitempty"`
	SID        string   `json:"sid,omitempty"`
	UserID     string   `json:"user_id,omitempty"`
	LoginName  string   `json:"login_name,omitempty"`
	Node       string   `json:"node,omitempty"`
	Tags       []string `json:"tags,omitempty"`
	Path       []string `json:"path,omitempty"`
}

type whoamiPosition struct {
	Session string `json:"session_id,omitempty"`
	Window  string `json:"window_id,omitempty"`
	Block   string `json:"block_id,omitempty"`
}

func (t *endpoint) newWhoamiCommand() *cobra.Command {
	var asJSON bool
	cmd := &cobra.Command{Use: "whoami", Args: cobra.NoArgs, RunE: func(cmd *cobra.Command, _ []string) error {
		return t.whoami(cmd, asJSON)
	}}
	cmd.Flags().BoolVar(&asJSON, "json", false, "output identity, server, and location as JSON")
	return cmd
}

func (t *endpoint) whoami(cmd *cobra.Command, asJSON bool) error {
	info, err := t.inspectWhoami(cmd)
	if err != nil {
		return err
	}
	if asJSON {
		return whoamiJSON(cmd.OutOrStdout(), info)
	}
	return renderWhoami(cmd.OutOrStdout(), info)
}

// ? The fixture groups raw server status under server.
func whoamiJSON(out io.Writer, info whoamiReport) error {
	return json.NewEncoder(out).Encode(info)
}

func (t *endpoint) inspectWhoami(cmd *cobra.Command) (whoamiReport, error) {
	var info whoamiReport
	raw, err := t.callAPIMethod(cmd, "", "server.whoami", nil)
	if err != nil {
		return info, err
	}
	if err := json.Unmarshal(raw, &info); err != nil {
		return info, err
	}
	info.Endpoint = t.server
	info.Server, err = t.readServerStatus(cmd)
	if err != nil {
		return info, err
	}
	info.Location, err = t.inspectWhoamiLocation(cmd)
	return info, err
}

func (t *endpoint) inspectWhoamiLocation(cmd *cobra.Command) (whoamiPosition, error) {
	session, block := os.Getenv("SPOT_SESSION"), os.Getenv("SPOT_BLOCK")
	if session == "" {
		return whoamiPosition{}, nil
	}
	if block == "" {
		return whoamiPosition{Session: session}, nil
	}
	// ? Location uses the fixture's block list and requires SPOT_SESSION when SPOT_BLOCK is set.
	lookup := placementLookup{endpoint: t, cmd: cmd, session: session}
	blocks, err := lookup.blockList()
	if err != nil {
		return whoamiPosition{}, err
	}
	return whoamiLocation(session, block, blocks), nil
}

func whoamiLocation(session, id string, blocks []placementBlock) whoamiPosition {
	for _, block := range blocks {
		if block.ID == id {
			return whoamiPosition{Session: session, Window: block.WindowID, Block: block.ID}
		}
	}
	return whoamiPosition{Session: session}
}

func renderWhoami(out io.Writer, info whoamiReport) error {
	var status statusReport
	if err := json.Unmarshal(info.Server, &status); err != nil {
		return err
	}
	principal := describePrincipal(info.Principal)
	if info.Account != "" {
		principal += ", acting as " + info.Account
	}
	if _, err := fmt.Fprintln(out, "principal:", principal); err != nil {
		return err
	}
	if err := renderServerStatus(out, info.Endpoint, status); err != nil {
		return err
	}
	location := info.Location
	placeholder := func(id string) string {
		if id == "" {
			return "-"
		}
		return id
	}
	_, err := fmt.Fprintf(out, "session: %s\nwindow: %s\nblock: %s\n", placeholder(location.Session), placeholder(location.Window), placeholder(location.Block))
	return err
}

func describePrincipal(p principalReport) string {
	name := p.Display
	if name == "" {
		name = p.Kind
	}
	if p.Transport != "" {
		name += " over " + p.Transport
	}
	if p.RemoteAddr != "" {
		name += " from " + p.RemoteAddr
	}
	return name
}
