package cli

import (
	"io"

	"github.com/spf13/cobra"
)

func newCompletionCommand() *cobra.Command {
	parent := &cobra.Command{Use: "completion", Args: cobra.NoArgs, RunE: func(cmd *cobra.Command, _ []string) error {
		return cmd.Help()
	}}
	parent.AddCommand(
		completionShellCommand("bash", func(cmd *cobra.Command) error {
			return cmd.Root().GenBashCompletionV2(cmd.OutOrStdout(), true)
		}),
		completionShellCommand("zsh", func(cmd *cobra.Command) error {
			return cmd.Root().GenZshCompletion(cmd.OutOrStdout())
		}),
		completionShellCommand("fish", func(cmd *cobra.Command) error {
			return cmd.Root().GenFishCompletion(cmd.OutOrStdout(), true)
		}),
		completionShellCommand("powershell", func(cmd *cobra.Command) error {
			return cmd.Root().GenPowerShellCompletionWithDesc(cmd.OutOrStdout())
		}),
		completionShellCommand("nu", func(cmd *cobra.Command) error {
			_, err := io.WriteString(cmd.OutOrStdout(), nushellCompletion)
			return err
		}),
	)
	return parent
}

func completionShellCommand(shell string, write func(*cobra.Command) error) *cobra.Command {
	return &cobra.Command{Use: shell, Args: cobra.NoArgs, RunE: func(cmd *cobra.Command, _ []string) error {
		return withExitStatus(1, write(cmd))
	}}
}

const nushellCompletion = `# Add this to config.nu to complete Spot commands.
let rex_completer = {|place|
    # Nushell 0.116 and later pass a record and keep the words in place.command.
    # Earlier releases pass that word list directly as the first argument. Naming
    # the parameter place matters, since 0.116 warns that any other positional
    # input is deprecated.
    let spans = if ($place | describe | str starts-with "list") {
        $place
    } else {
        $place.command
    }

    if (($spans | is-empty) or $spans.0 != "spot") {
        null
    } else {
        # Nushell includes the partial word as the final span, including an empty
        # span after a space. Cobra's completion protocol expects exactly that.
        let args = ($spans | skip 1)
        let result = (^spot __complete ...$args | complete)
        let lines = ($result.stdout | lines)
        let directive = ($lines | last | str replace ':' '' | into int)

        # A record list already suppresses file completion, so only Cobra's error
        # bit needs special handling here. The final line is protocol metadata.
        if ($directive bit-and 1) != 0 {
            []
        } else {
            $lines
            | drop 1
            | each {|line|
                let fields = ($line | split row "\t")
                {
                    value: ($fields | first)
                    description: ($fields | get -o 1 | default "")
                }
            }
        }
    }
}

$env.config.completions.external = {
    enable: true
    completer: $rex_completer
}
`
