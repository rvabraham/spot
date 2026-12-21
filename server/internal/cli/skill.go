package cli

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"

	"github.com/spf13/cobra"
)

const skillGuide = "---\nname: spot\ndescription: Use the Spot terminal and workspace multiplexer.\n---\n\n# Spot\n\nRun `spot --help` for commands. Use `spot ls` to list sessions, `spot block ls` to find panes and `spot capture` to inspect their output. Use `spot api ls` for structured operations.\n"

type skillOptions struct {
	agents                                      []string
	project, dryRun, force, json, sessionNaming bool
}

type skillHarness struct {
	id, env, account, project string
}

var skillHarnesses = []skillHarness{
	{"claude", "CLAUDE_CONFIG_DIR", ".claude", ".claude"},
	{"codex", "CODEX_HOME", ".agents", ".agents"},
	{"opencode", "OPENCODE_CONFIG_DIR", ".config/opencode", ".opencode"},
	{"pi", "PI_CODING_AGENT_DIR", ".pi/agent", ".pi"},
}

func newSkillCommand() *cobra.Command {
	cmd := &cobra.Command{Use: "skill", Args: cobra.NoArgs, RunE: func(cmd *cobra.Command, _ []string) error { return cmd.Help() }}
	cmd.AddCommand(newSkillStatusCommand(), newSkillSetupCommand(), newSkillRemoveCommand(), newSkillShowCommand())
	return cmd
}

func newSkillStatusCommand() *cobra.Command {
	var opts skillOptions
	cmd := &cobra.Command{Use: "status", Args: cobra.NoArgs, RunE: func(cmd *cobra.Command, _ []string) error {
		return runSkillStatus(cmd, opts)
	}}
	cmd.Flags().BoolVar(&opts.project, "project", false, "report on the current repository")
	cmd.Flags().BoolVar(&opts.json, "json", false, "output JSON")
	return cmd
}

func newSkillSetupCommand() *cobra.Command {
	var opts skillOptions
	cmd := &cobra.Command{Use: "setup", Args: cobra.NoArgs, RunE: func(cmd *cobra.Command, _ []string) error {
		return runSkillPlan(cmd, opts, false)
	}}
	addSkillPlanFlags(cmd, &opts)
	cmd.Flags().BoolVar(&opts.force, "force", false, "replace a foreign Spot skill")
	cmd.Flags().BoolVar(&opts.sessionNaming, "session-naming", false, "tell agents to name the session")
	return cmd
}

func newSkillRemoveCommand() *cobra.Command {
	var opts skillOptions
	cmd := &cobra.Command{Use: "remove", Args: cobra.NoArgs, RunE: func(cmd *cobra.Command, _ []string) error {
		return runSkillPlan(cmd, opts, true)
	}}
	addSkillPlanFlags(cmd, &opts)
	return cmd
}

// ? The guide is rewritten for the clean fixture.
func newSkillShowCommand() *cobra.Command {
	return &cobra.Command{Use: "show", Args: cobra.NoArgs, RunE: func(cmd *cobra.Command, _ []string) error {
		_, err := fmt.Fprint(cmd.OutOrStdout(), skillGuide)
		return err
	}}
}

func addSkillPlanFlags(cmd *cobra.Command, opts *skillOptions) {
	cmd.Flags().StringSliceVar(&opts.agents, "agent", nil, "select an agent ("+strings.Join(knownAgentIDs(), ", ")+")")
	cmd.Flags().BoolVar(&opts.project, "project", false, "use the current repository")
	cmd.Flags().BoolVar(&opts.dryRun, "dry-run", false, "report changes without writing them")
	cmd.Flags().BoolVar(&opts.json, "json", false, "output JSON")
}

func knownAgentIDs() []string {
	return []string{"claude", "codex", "opencode", "pi"}
}

func userHomeDir() (string, error) {
	home, err := os.UserHomeDir()
	if err == nil && !filepath.IsAbs(home) {
		err = errors.New("home directory must be absolute")
	}
	return home, err
}

func skillTarget(project bool) (string, error) {
	if !project {
		return userHomeDir()
	}
	dir, err := os.Getwd()
	if err != nil {
		return "", err
	}
	for {
		if _, err := os.Lstat(filepath.Join(dir, ".git")); err == nil {
			return dir, nil
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return "", errors.New("--project must be run inside a repository")
		}
		dir = parent
	}
}

type skillItem struct {
	Agent    string `json:"agent"`
	Detected bool   `json:"detected"`
	Path     string `json:"path"`
	State    string `json:"state"`
	Change   string `json:"change,omitempty"`
}

func skillItems(opts skillOptions, full bool) ([]skillItem, error) {
	root, err := skillTarget(opts.project)
	if err != nil {
		return nil, err
	}
	for _, id := range opts.agents {
		if !slices.Contains(knownAgentIDs(), id) {
			return nil, fmt.Errorf("unknown agent %q", id)
		}
	}
	items := []skillItem{}
	for _, harness := range skillHarnesses {
		if len(opts.agents) > 0 && !slices.Contains(opts.agents, harness.id) {
			continue
		}
		dir := filepath.Join(root, harness.account)
		if opts.project {
			dir = filepath.Join(root, harness.project)
		} else if value := os.Getenv(harness.env); value != "" {
			if !filepath.IsAbs(value) {
				return nil, fmt.Errorf("%s must name an absolute directory", harness.env)
			}
			dir = value
		}
		_, dirErr := os.Stat(dir)
		_, binErr := exec.LookPath(harness.id)
		detected := dirErr == nil || binErr == nil
		if full || detected || len(opts.agents) > 0 {
			items = append(items, inspectSkillItem(harness.id, detected, dir))
		}
	}
	if len(items) == 0 {
		items = append(items, inspectSkillItem("shared", false, filepath.Join(root, ".agents")))
	}
	return items, nil
}

const skillMarker = "\n<!-- installed by clean Spot -->\n"

func inspectSkillItem(id string, detected bool, dir string) skillItem {
	item := skillItem{Agent: id, Detected: detected, Path: filepath.Join(dir, "skills", "spot", "SKILL.md")}
	info, err := os.Lstat(item.Path)
	switch {
	case errors.Is(err, os.ErrNotExist):
		item.State = "missing"
	case err != nil:
		item.State = "unreadable"
	case !info.Mode().IsRegular():
		item.State = "foreign"
	default:
		raw, err := os.ReadFile(item.Path)
		switch {
		case err != nil:
			item.State = "unreadable"
		case string(raw) == skillGuide+skillMarker:
			item.State = "current"
		case strings.HasSuffix(string(raw), skillMarker):
			item.State = "outdated"
		default:
			item.State = "foreign"
		}
	}
	return item
}

func runSkillStatus(cmd *cobra.Command, opts skillOptions) error {
	items, err := skillItems(opts, true)
	if err != nil {
		return err
	}
	if opts.json {
		return renderSkillStatusJSON(cmd.OutOrStdout(), items)
	}
	return renderSkillStatus(cmd.OutOrStdout(), items)
}

// ? Only the skill document is managed; native agent hooks are not installed.
func runSkillPlan(cmd *cobra.Command, opts skillOptions, remove bool) error {
	if cmd.Flags().Changed("session-naming") {
		return errors.New("session naming hooks are not supported by the fixture")
	}
	items, err := skillItems(opts, remove)
	if err != nil {
		return err
	}
	seen := make(map[string]bool)
	for i := range items {
		item := &items[i]
		if seen[item.Path] {
			continue
		}
		seen[item.Path] = true
		switch {
		case remove && (item.State == "current" || item.State == "outdated"):
			item.Change = "remove"
		case !remove && (item.State == "missing" || item.State == "outdated" || item.State == "foreign" && opts.force):
			item.Change = "write"
		case !remove && (item.State == "foreign" || item.State == "unreadable"):
			item.Change = "skip"
		}
		if !opts.dryRun {
			if err := applySkillItem(*item); err != nil {
				return err
			}
		}
	}
	if opts.json {
		return renderSkillPlanJSON(cmd.OutOrStdout(), items, opts.dryRun)
	}
	return renderSkillPlan(cmd.OutOrStdout(), items, opts.dryRun)
}

func applySkillItem(item skillItem) error {
	switch item.Change {
	case "remove":
		return os.Remove(item.Path)
	case "write":
		dir := filepath.Dir(item.Path)
		if err := os.MkdirAll(dir, 0700); err != nil {
			return err
		}
		stage, err := os.CreateTemp(dir, ".spot-skill-*")
		if err != nil {
			return err
		}
		defer os.Remove(stage.Name())
		_, err = stage.WriteString(skillGuide + skillMarker)
		if err := errors.Join(err, stage.Close()); err != nil {
			return err
		}
		if item.State == "missing" {
			return os.Link(stage.Name(), item.Path)
		}
		return os.Rename(stage.Name(), item.Path)
	}
	return nil
}
