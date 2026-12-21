package cli

import (
	"errors"
	"fmt"

	"github.com/spf13/cobra"
)

func (a *App) newInternalCommand(t *endpoint) *cobra.Command {
	cmd := &cobra.Command{Use: "__internal", Hidden: true, Args: cobra.NoArgs, RunE: func(*cobra.Command, []string) error { return nil }}
	cmd.AddCommand(t.newInternalDialStdioCommand(), t.newInternalAutostartStatusCommand(), newInternalSkillCommand(), newLoginServerSessionCommand())
	cmd.AddCommand(newInternalPairJoinCommand(), newInternalPairProxyCommand(), newInternalWebSocketProxyCommand())
	return cmd
}

func newInternalSkillCommand() *cobra.Command {
	var naming bool
	cmd := &cobra.Command{Use: "skill", Args: cobra.NoArgs, RunE: func(cmd *cobra.Command, _ []string) error {
		if naming {
			// ? Session naming instructions depend on native agent hooks.
			return errors.New("session naming hooks are not supported by the fixture")
		}
		_, err := fmt.Fprint(cmd.OutOrStdout(), skillGuide)
		return err
	}}
	cmd.Flags().BoolVar(&naming, "feature-session-naming", false, "tell the agent to name the session after its task")
	return cmd
}
