package cli

import (
	"path/filepath"
	"runtime"
	"time"

	"github.com/rvabraham/spot/server/internal/localendpoint"
	"github.com/spf13/cobra"
)

var rootHelpOrder = map[string][]string{
	"common":     {"new", "ls", "run", "split", "do", "send", "send-key", "capture", "kill", "app", "open", "cp", "forward", "microphone", "speaker"},
	"layout":     {"focus", "zoom", "move", "swap", "resize"},
	"resources":  {"session", "window", "block", "client"},
	"automation": {"events", "wait", "api", "actions"},
	"server":     {"server", "config", "keymap", "login-server", "home", "hosts", "whoami"},
	"other":      {"completion", "terminfo", "skill", "help", "version"},
}

// ? This command subset accepts explicit HTTP/WebSocket endpoints.
func NewRoot() *cobra.Command {
	app := new(App)
	app.initialize()
	return app.newRootCommand()
}

func (a *App) newRootCommand() *cobra.Command {
	target := endpoint{autostartEnabled: true, color: "auto", env: a.WorldEnv}
	root := &cobra.Command{Use: "spot", Short: "The multiplexer for all work.", SilenceUsage: true, SilenceErrors: true, RunE: func(cmd *cobra.Command, _ []string) error { return cmd.Help() }}
	style := func(cmd *cobra.Command) helpStyle {
		return helpStyle(colorEnabled(target.color, a.WorldEnv, cmd.OutOrStdout()))
	}
	root.SetHelpFunc(func(cmd *cobra.Command, _ []string) { style(cmd).render(cmd) })
	root.PersistentFlags().StringVarP(&target.server, "server", "S", "", "control server URL")
	root.PersistentFlags().StringVarP(&target.client, "client", "C", "", "select client")
	_ = root.RegisterFlagCompletionFunc("client", target.completeClient)
	root.PersistentFlags().DurationVar(&target.timeout, "timeout", 10*time.Second, "request timeout")
	root.PersistentFlags().BoolVar(&target.autostartEnabled, "autostart", true, "allow starting a missing local server")
	root.PersistentFlags().Var(&target.color, "color", "set color to auto, always, or never")
	var verbose int
	root.PersistentFlags().CountVarP(&verbose, "verbose", "v", "increase diagnostic verbosity (repeatable)")
	root.PersistentPreRun = func(cmd *cobra.Command, _ []string) {
		a.resolveAutostart(cmd, &target)
		if !cmd.Flags().Changed("server") && (runtime.GOOS == "windows" || runtime.GOOS == "linux" || runtime.GOOS == "darwin") {
			target.server = a.WorldEnv.Getenv("SPOT_SERVER")
			if target.server == "" && runtime.GOOS == "linux" {
				target.useDefaultServer()
				target.inferredServer = target.server != ""
			}
			if target.server == "" && runtime.GOOS == "darwin" {
				if home := a.WorldEnv.Getenv("HOME"); filepath.IsAbs(home) {
					target.server = (localendpoint.Endpoint{Network: "unix", Address: filepath.Join(home, "Library", "Application Support", "spot", "server.sock")}).String()
					target.inferredServer = true
				}
			}
		}
	}
	clients := target.newClientCommand()
	hosts := target.newHostsCommand()
	root.AddCommand(target.newServerCommand(), target.newSessionCommand(), clients, hosts, target.newBlockCommand(), target.newWindowCommand(), target.newSessionListCommand(), target.newSessionCreateCommand(), target.newSessionKillCommand(), target.newRunOrSplitCommand(false), target.newRunOrSplitCommand(true), target.newWhoamiCommand(), a.newVersionCommand(), target.newAPICommand(), newCompletionCommand())
	root.AddCommand(target.newZoomCommandWithDescription())
	root.AddCommand(target.newPairCommand())
	root.AddCommand(target.newCpCommand(), target.newFocusCommand(), target.newMoveCommandWithDescription(), target.newSwapCommandWithDescription())
	root.AddCommand(target.newBlockSendCommand(), target.newCaptureCommandWithDescription())
	root.AddCommand(target.newBlockSendKeyCommand())
	root.AddCommand(target.newEventsCommand())
	root.AddCommand(target.newWaitCommand())
	root.AddCommand(target.newActionsCommand(), target.newDoCommand())
	root.AddCommand(target.newOpenCommand(&verbose), a.newAppCommand())
	root.AddCommand(target.newForwardCommand())
	root.AddCommand(target.newAudioCommand("microphone"), target.newAudioCommand("speaker"))
	root.AddCommand(target.newKeymapCommand())
	root.AddCommand(target.newConfigCommand())
	root.AddCommand(target.newHomeCommand())
	root.AddCommand(newTerminfoCommand())
	root.AddCommand(newSkillCommand())
	root.AddCommand(a.newInternalCommand(&target), newLoginServerCommand())
	addReferenceCommands(root, style)
	root.AddGroup(
		&cobra.Group{ID: "common", Title: "Common commands"},
		&cobra.Group{ID: "layout", Title: "Layout"},
		&cobra.Group{ID: "resources", Title: "Resources"},
		&cobra.Group{ID: "automation", Title: "Automation"},
		&cobra.Group{ID: "server", Title: "Server"},
		&cobra.Group{ID: "other", Title: "Other"},
	)
	root.SetHelpCommandGroupID("other")
	root.SetCompletionCommandGroupID("other")
	for _, child := range root.Commands() {
		for _, group := range root.Groups() {
			for _, name := range rootHelpOrder[group.ID] {
				if child.Name() == name {
					child.GroupID = group.ID
				}
			}
		}
	}
	return root
}
