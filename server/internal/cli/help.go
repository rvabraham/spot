package cli

import (
	"fmt"
	"io"
	"slices"
	"strings"
	"text/tabwriter"

	"github.com/spf13/cobra"
	"github.com/spf13/pflag"
)

// ? The clean CLI uses plain headings rather than native color styling.
func (t *endpoint) renderHelp(cmd *cobra.Command) {
	out := cmd.OutOrStdout()
	if help := networkHelp[cmd.CommandPath()]; help != "" {
		if colorEnabled(t.color, t.env, out) {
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
	fmt.Fprintf(out, "\nUsage:\n  %s\n", cmd.UseLine())
	renderCommandGroups(out, cmd)
	renderFlagGroup(out, "Options", cmd.LocalFlags())
	renderFlagGroup(out, "Global options", cmd.InheritedFlags())
}

func renderCommandGroups(out io.Writer, cmd *cobra.Command) {
	var commands []*cobra.Command
	for _, child := range cmd.Commands() {
		if child.IsAvailableCommand() || (child.Name() == "help" && !child.Hidden && child.Deprecated == "") {
			commands = append(commands, child)
		}
	}
	groups := cmd.Groups()
	if len(groups) == 0 {
		renderCommands(out, "Commands", commands, nil, false)
		return
	}
	for _, group := range groups {
		var children []*cobra.Command
		for _, child := range commands {
			if child.GroupID == group.ID {
				children = append(children, child)
			}
		}
		renderCommands(out, group.Title, children, rootHelpOrder[group.ID], group.ID == "other")
	}
	var ungrouped []*cobra.Command
	for _, child := range commands {
		if child.GroupID == "" {
			ungrouped = append(ungrouped, child)
		}
	}
	renderCommands(out, "Additional commands", ungrouped, nil, false)
}

func renderCommands(out io.Writer, title string, commands []*cobra.Command, order []string, other bool) {
	if len(commands) == 0 {
		return
	}
	fmt.Fprintf(out, "\n%s:\n", title)
	w := tabwriter.NewWriter(out, 0, 0, 2, ' ', 0)
	for _, command := range commandsInDisplayOrder(commands, order, other) {
		fmt.Fprintf(w, "  %s\t%s\n", commandDisplayName(command), command.Short)
	}
	w.Flush()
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
func renderFlagGroup(out io.Writer, title string, flags *pflag.FlagSet) {
	if usage := flags.FlagUsages(); usage != "" {
		fmt.Fprintf(out, "\n%s:\n%s", title, usage)
	}
}
