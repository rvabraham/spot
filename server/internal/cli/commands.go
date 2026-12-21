package cli

import (
	_ "embed"
	"fmt"
	"strings"

	"github.com/spf13/cobra"
)

//go:embed command-reference.md
var commandReference string

func addReferenceCommands(root *cobra.Command, style func(*cobra.Command) helpStyle) {
	for _, section := range strings.Split(commandReference, "\n## spot ")[1:] {
		path, body, ok := strings.Cut(section, "\n")
		if !ok {
			continue
		}
		words := strings.Fields(path)
		parent := root
		for _, word := range words {
			var child *cobra.Command
			for _, existing := range parent.Commands() {
				if existing.Name() == word {
					child = existing
					break
				}
			}
			if child == nil {
				child = newCommand(word)
				parent.AddCommand(child)
			}
			parent = child
		}
		_, body, _ = strings.Cut(body, "```text\n")
		body, _, _ = strings.Cut(body, "\n```")
		if parent.Short == "" {
			parent.Short, _, _ = strings.Cut(strings.TrimSpace(body), "\n")
		}
		if parent.RunE == nil && path != "help" && path != "completion" && !strings.HasPrefix(path, "completion ") {
			help := root.HelpFunc()
			parent.SetHelpFunc(func(cmd *cobra.Command, args []string) {
				if cmd == parent {
					s := style(cmd)
					styled := body
					for _, title := range []string{"Usage:", "Options:", "Global options:", "Commands:"} {
						styled = strings.ReplaceAll(styled, "\n"+title+"\n", "\n"+s.wrap("1", title)+"\n")
					}
					fmt.Fprintln(cmd.OutOrStdout(), s.highlightOptions(styled))
				} else {
					help(cmd, args)
				}
			})
		}
	}
	var unimplemented func(*cobra.Command)
	unimplemented = func(parent *cobra.Command) {
		if parent.Name() == "completion" || parent.Name() == "help" {
			return
		}
		if !parent.HasSubCommands() && !parent.Runnable() {
			parent.RunE = unavailableCommand
		}
		for _, child := range parent.Commands() {
			unimplemented(child)
		}
	}
	unimplemented(root)
}

// ? The fixture populates descriptive fields from the captured help separately.
func newCommand(use string) *cobra.Command {
	cmd := &cobra.Command{Use: use}
	cmd.Flags().SortFlags = false
	return cmd
}

func unavailableCommand(cmd *cobra.Command, _ []string) error {
	return commandUnavailable(cmd)
}
