package cli

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/spf13/cobra"
	"github.com/rvabraham/spot/server/blocks/terminal"
)

func newTerminfoStatusCommand() *cobra.Command {
	var asJSON bool
	cmd := &cobra.Command{Use: "status", Args: cobra.NoArgs, RunE: func(cmd *cobra.Command, _ []string) error {
		return runTerminfoStatus(cmd, asJSON)
	}}
	cmd.Flags().BoolVar(&asJSON, "json", false, "output the report as JSON")
	return cmd
}

type terminfoStatusReport struct {
	Term     string   `json:"term"`
	Reason   string   `json:"reason"`
	Entry    string   `json:"entry,omitempty"`
	Searched []string `json:"searched"`
	Guard    string   `json:"guard,omitempty"`
	Include  string   `json:"include,omitempty"`
	Hosts    []string `json:"hosts,omitempty"`
}

// ? Only the account database and a literal account-local Include are checked.
func runTerminfoStatus(cmd *cobra.Command, asJSON bool) error {
	home, err := os.UserHomeDir()
	if err != nil {
		return err
	}
	decision := terminal.DecideTerm(home, os.Getenv("SPOT_TERM"))
	report := terminfoStatusReport{Term: decision.Name, Reason: decision.Reason, Entry: decision.Entry, Searched: []string{decision.Directory}}
	if hosts, err := terminfoHostsPath(); err == nil {
		report.Hosts, _ = readTerminfoHosts(hosts)
		guard := filepath.Join(filepath.Dir(hosts), "ssh_config")
		if info, err := os.Lstat(guard); err == nil && info.Mode().IsRegular() {
			report.Guard = guard
			if cfg, err := os.ReadFile(sshConfigFile(home)); err == nil {
				for _, line := range strings.Split(string(cfg), "\n") {
					if terminfoIncludeMatches(line, guard) {
						report.Include = sshConfigFile(home)
						break
					}
				}
			}
		}
	}
	if asJSON {
		return renderTerminfoStatusJSON(cmd.OutOrStdout(), report)
	}
	return renderTerminfoStatus(cmd.OutOrStdout(), report)
}

// ? System and SSH guard fields are unavailable in the fixture.
func renderTerminfoStatusJSON(out io.Writer, report terminfoStatusReport) error {
	return json.NewEncoder(out).Encode(report)
}

func renderTerminfoStatus(out io.Writer, report terminfoStatusReport) error {
	for _, line := range []string{
		terminfoStatusClientLine(report),
		terminfoStatusIncludeLine(report),
		terminfoStatusHostsLine(report),
		terminfoStatusDowngradeLine(report),
		terminfoStatusConclusion(report),
	} {
		if line != "" {
			if _, err := fmt.Fprintln(out, line); err != nil {
				return err
			}
		}
	}
	return terminfoStatusEnvironment(out)
}

func terminfoStatusClientLine(report terminfoStatusReport) string {
	return fmt.Sprintf("TERM=%s (%s)", report.Term, report.Reason)
}

func terminfoStatusIncludeLine(report terminfoStatusReport) string {
	if report.Include == "" {
		return ""
	}
	return fmt.Sprintf("SSH config includes %s from %s", report.Guard, report.Include)
}

func terminfoStatusHostsLine(report terminfoStatusReport) string {
	if len(report.Hosts) == 0 {
		return ""
	}
	return "SSH hosts with xterm-rex: " + quotedList(report.Hosts)
}

func quotedList(items []string) string {
	quoted := make([]string, len(items))
	for i, item := range items {
		quoted[i] = strconv.Quote(item)
	}
	return strings.Join(quoted, ", ")
}

// ? No effective SSH configuration probe is run for status.
func terminfoStatusDowngradeLine(report terminfoStatusReport) string {
	if report.Guard == "" {
		return ""
	}
	return "SSH TERM downgrade not verified"
}

func terminfoStatusGuardWarnings(report terminfoStatusReport) []string {
	var warnings []string
	if report.Guard != "" && report.Include == "" {
		warnings = append(warnings, "the account guard has no literal Include")
	}
	if warning := terminfoStatusHostsWarning(report); warning != "" {
		warnings = append(warnings, warning)
	}
	return warnings
}

func terminfoStatusHostsWarning(report terminfoStatusReport) string {
	if len(report.Hosts) != 0 && report.Guard == "" {
		return "recorded hosts have no account guard"
	}
	return ""
}

func terminfoStatusConclusion(report terminfoStatusReport) string {
	return strings.Join(terminfoStatusGuardWarnings(report), "\n")
}

func terminfoStatusEnvironment(out io.Writer) error {
	if _, err := fmt.Fprint(out, "\nThis is what a server started with this environment would decide. A running server\ndecides from its own environment, which can differ.\n"); err != nil {
		return err
	}
	if term := shellTerm(); term != "" {
		_, err := fmt.Fprintf(out, "This shell was started by a Spot server, and it was given TERM=%s.\n", term)
		return err
	}
	return nil
}

func shellTerm() string {
	if os.Getenv("TERM_PROGRAM") == "spot" {
		return os.Getenv("TERM")
	}
	return ""
}
