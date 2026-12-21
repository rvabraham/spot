package cli

import (
	"fmt"
	"io"
	"regexp"
	"slices"
	"strings"
	"text/tabwriter"

	"github.com/spf13/cobra"
	"github.com/spf13/pflag"
)

type helpStyle bool

func (s helpStyle) wrap(code, value string) string {
	if s {
		return "\x1b[" + code + "m" + value + "\x1b[0m"
	}
	return value
}

func (s helpStyle) render(cmd *cobra.Command) {
	out := cmd.OutOrStdout()
	if help := networkHelp[cmd.CommandPath()]; help != "" {
		if s {
			help = colorNetworkHelp(help)
		}
		fmt.Fprintln(out, help)
		return
	}
	if description := strings.TrimSpace(cmd.Long); description != "" {
		fmt.Fprintln(out, description)
	} else if cmd.Short != "" {
		fmt.Fprintln(out, cmd.Short)
	}
	fmt.Fprintf(out, "\n%s\n  %s\n", s.wrap("1", "Usage:"), cmd.UseLine())
	s.renderCommandGroups(out, cmd)
	s.renderFlagGroup(out, "Options", cmd.LocalFlags())
	s.renderFlagGroup(out, "Global options", cmd.InheritedFlags())
}

func (s helpStyle) renderCommandGroups(out io.Writer, cmd *cobra.Command) {
	var commands []*cobra.Command
	for _, child := range cmd.Commands() {
		if child.IsAvailableCommand() || (child.Name() == "help" && !child.Hidden && child.Deprecated == "") {
			commands = append(commands, child)
		}
	}
	groups := cmd.Groups()
	if len(groups) == 0 {
		s.renderCommands(out, "Commands", commands, nil, false)
		return
	}
	for _, group := range groups {
		var children []*cobra.Command
		for _, child := range commands {
			if child.GroupID == group.ID {
				children = append(children, child)
			}
		}
		s.renderCommands(out, group.Title, children, rootHelpOrder[group.ID], group.ID == "other")
	}
	var ungrouped []*cobra.Command
	for _, child := range commands {
		if child.GroupID == "" {
			ungrouped = append(ungrouped, child)
		}
	}
	s.renderCommands(out, "Additional commands", ungrouped, nil, false)
}

func (s helpStyle) renderCommands(out io.Writer, title string, commands []*cobra.Command, order []string, other bool) {
	if len(commands) == 0 {
		return
	}
	fmt.Fprintf(out, "\n%s\n", s.wrap("1", title+":"))
	w := tabwriter.NewWriter(out, 0, 0, 2, ' ', tabwriter.StripEscape)
	for _, command := range commandsInDisplayOrder(commands, order, other) {
		fmt.Fprintf(w, "  %s%s%s\t%s\n", s.tabEscape("\x1b[36m"), commandDisplayName(command), s.tabEscape("\x1b[0m"), command.Short)
	}
	w.Flush()
}

func (s helpStyle) tabEscape(value string) string {
	if s {
		return string(tabwriter.Escape) + value + string(tabwriter.Escape)
	}
	return ""
}

func commandsInDisplayOrder(commands []*cobra.Command, order []string, other bool) []*cobra.Command {
	commands = slices.Clone(commands)
	rank := func(command *cobra.Command) int {
		if other {
			switch command.Name() {
			case "help":
				return len(order) + 1
			case "version":
				return len(order) + 2
			}
		}
		if i := slices.Index(order, command.Name()); i >= 0 {
			return i
		}
		return len(order)
	}
	slices.SortStableFunc(commands, func(a, b *cobra.Command) int { return rank(a) - rank(b) })
	return commands
}

func commandDisplayName(cmd *cobra.Command) string {
	if len(cmd.Aliases) == 0 {
		return cmd.Name()
	}
	return cmd.Name() + ", " + strings.Join(cmd.Aliases, ", ")
}

// ? Uses pflag's placeholder and default formatting.
func (s helpStyle) renderFlagGroup(out io.Writer, title string, flags *pflag.FlagSet) {
	if usage := flags.FlagUsages(); usage != "" {
		fmt.Fprintf(out, "\n%s\n%s", s.wrap("1", title+":"), s.highlightOptions(usage))
	}
}

var helpOption = regexp.MustCompile(`^ {2,6}(?:-[\w], )?--[\w-]+`)

func (s helpStyle) highlightOptions(usage string) string {
	if !s {
		return usage
	}
	lines := strings.Split(usage, "\n")
	for i, line := range lines {
		if helpOption.MatchString(line) {
			indent := len(line) - len(strings.TrimLeft(line, " "))
			option, desc, _ := strings.Cut(line[indent:], "  ")
			lines[i] = s.wrap("36", line[:indent]+option) + "  " + desc
		}
	}
	return strings.Join(lines, "\n")
}
