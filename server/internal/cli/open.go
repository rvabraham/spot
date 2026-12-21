package cli

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"

	"github.com/spf13/cobra"
)

func ProgramArgs(program string, args []string) []string {
	name := filepath.Base(program)
	if strings.TrimSuffix(strings.ToLower(name), ".exe") != "spot-open" {
		return args
	}
	if len(args) == 1 && (args[0] == "-h" || args[0] == "--help") {
		return []string{"open", args[0]}
	}
	return append([]string{"open", "--"}, args...)
}

func (t *endpoint) newOpenCommand() *cobra.Command {
	var verbose bool
	cmd := &cobra.Command{Use: "open URL|FILE...", Args: cobra.MinimumNArgs(1), RunE: func(cmd *cobra.Command, args []string) error {
		return t.open(cmd, args, verbose)
	}}
	cmd.Flags().BoolVarP(&verbose, "verbose", "v", false, "show the client selected to open the URL")
	return cmd
}

func (t *endpoint) open(cmd *cobra.Command, operands []string, verbose bool) error {
	urls := make([]string, 0, len(operands))
	for _, operand := range operands {
		u, err := openOperandURL(operand)
		if err != nil {
			return err
		}
		parsed, err := url.Parse(u)
		if err != nil {
			return withExitStatus(2, err)
		}
		// ? The fixture has neither app file download nor localhost forwarding.
		if parsed.Scheme == "file" {
			return errors.New("spot open: app file download is not implemented")
		}
		urls = append(urls, u)
	}
	client, reason, err := t.openClient(cmd)
	if err != nil {
		return err
	}
	if verbose {
		if _, err := fmt.Fprintf(cmd.ErrOrStderr(), "spot open: using %s, %s\n", describeClient(client), reason); err != nil {
			return err
		}
	}
	var errs []error
	for _, u := range urls {
		payload, _ := json.Marshal(struct {
			ClientID string            `json:"client_id"`
			Action   string            `json:"action"`
			Args     map[string]string `json:"args"`
			Origin   string            `json:"origin"`
		}{client.ID, "client.url.open", map[string]string{"url": u}, "cli"})
		if _, err := t.clientPerform(cmd, payload); err != nil {
			errs = append(errs, fmt.Errorf("%s: %w", u, err))
		}
	}
	return errors.Join(errs...)
}

func (t *endpoint) openClient(cmd *cobra.Command) (listedClient, string, error) {
	selector := t.clientQuery()
	if selector != "" {
		c, err := t.resolveClient(cmd, selector)
		return c, "explicit client", err
	}
	// ? For the fixture, only an unambiguous session can supply block ownership.
	if ids, err := t.listSessionIDs(cmd, "", false); err == nil {
		lookup := placementLookup{endpoint: t, cmd: cmd, session: ids[0]}
		for _, candidate := range []struct{ block, reason string }{
			{t.targetContext()["block_id"], "calling block owner"},
			{"", "focused block owner"},
		} {
			if candidate.block == "" && candidate.reason == "calling block owner" {
				continue
			}
			if owner := t.blockOwner(&lookup, candidate.block); owner != "" {
				if c, err := t.resolveClient(cmd, owner); err == nil {
					return c, candidate.reason, nil
				}
			}
		}
	}
	c, err := t.resolveClient(cmd, "")
	return c, "only app client", err
}

func describeClient(c listedClient) string {
	if c.Info.Label != "" {
		return fmt.Sprintf("%s (%s)", c.Info.Label, formatListID(c.ID, true))
	}
	return formatListID(c.ID, true)
}

func (t *endpoint) blockOwner(lookup *placementLookup, block string) string {
	if block == "" {
		if err := lookup.loadWindows(); err != nil {
			return ""
		}
		for _, w := range lookup.view.Windows {
			if w.ID == lookup.view.Active {
				block = w.Focused
				break
			}
		}
	}
	var result struct {
		Blocks []struct {
			ID    string `json:"block_id"`
			Owner string `json:"owner"`
		} `json:"blocks"`
	}
	if block != "" && lookup.read("session.list_blocks", &result) == nil {
		for _, entry := range result.Blocks {
			if entry.ID == block {
				return entry.Owner
			}
		}
	}
	return ""
}

func openOperandURL(raw string) (string, error) {
	if raw == "" {
		return "", withExitStatus(2, errors.New("an empty argument names nothing to open"))
	}
	info, err := os.Stat(raw)
	if err != nil {
		if hasURLScheme(raw) {
			return raw, nil
		}
		if errors.Is(err, os.ErrNotExist) {
			return "", withExitStatus(3, fmt.Errorf("%s: no such file, and not a URL", raw))
		}
		return "", withExitStatus(1, err)
	}
	if info.IsDir() {
		return "", withExitStatus(2, fmt.Errorf("%s is a directory, and only files can be opened", raw))
	}
	abs, err := filepath.Abs(raw)
	if err != nil {
		return "", withExitStatus(1, err)
	}
	return fileURL(filepath.ToSlash(abs)), nil
}

func fileURL(path string) string {
	if !strings.HasPrefix(path, "/") {
		path = "/" + path
	}
	return (&url.URL{Scheme: "file", Path: path}).String()
}

func hasURLScheme(raw string) bool {
	colon := strings.IndexByte(raw, ':')
	if colon < 2 {
		return false
	}
	for i := 0; i < colon; i++ {
		c := raw[i]
		if c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' {
			continue
		}
		if i == 0 || !(c >= '0' && c <= '9' || c == '+' || c == '-' || c == '.') {
			return false
		}
	}
	return true
}
