package cli

import (
	"encoding/json"
	"fmt"
	"io"
	"strings"
)

func renderSkillPlan(out io.Writer, items []skillItem, dryRun bool) error {
	if notes := skillPlanNotes(items, dryRun); notes != "" {
		if _, err := fmt.Fprintln(out, notes); err != nil {
			return err
		}
	}
	for _, item := range items {
		if item.Change != "" {
			if _, err := fmt.Fprintf(out, "%s: %s (%s)\n", item.Agent, item.Change, item.Path); err != nil {
				return err
			}
		}
	}
	return nil
}

// ? Only dry-run and skipped skills produce plan notes in the fixture.
func skillPlanNotes(items []skillItem, dryRun bool) string {
	var notes []string
	if dryRun {
		notes = append(notes, "Dry run: no changes made.")
	}
	for _, item := range items {
		if item.Change == "skip" {
			notes = append(notes, fmt.Sprintf("%s: leaving %s skill alone", item.Agent, item.State))
		}
	}
	if len(items) > 1 {
		notes = append(notes, "Agents: "+harnessNames(items))
	}
	return strings.Join(notes, "\n")
}

func harnessNames(items []skillItem) string {
	names := make([]string, len(items))
	for i, item := range items {
		names[i] = item.Agent
	}
	return strings.Join(names, ", ")
}

func renderSkillStatus(out io.Writer, items []skillItem) error {
	for _, item := range items {
		if _, err := fmt.Fprintln(out, skillItemLine(item)); err != nil {
			return err
		}
	}
	return nil
}

func skillItemLine(item skillItem) string {
	return fmt.Sprintf("%s: skill %s (%s)", item.Agent, item.State, item.Path)
}

// ? Fixture JSON omits hooks, approval and superseded paths.
func renderSkillStatusJSON(out io.Writer, items []skillItem) error {
	return writeSkillJSON(out, map[string]any{"agents": items})
}

func renderSkillPlanJSON(out io.Writer, items []skillItem, dryRun bool) error {
	return writeSkillJSON(out, map[string]any{"dry_run": dryRun, "agents": items})
}

func writeSkillJSON(out io.Writer, value any) error {
	e := json.NewEncoder(out)
	e.SetIndent("", "  ")
	return e.Encode(value)
}
