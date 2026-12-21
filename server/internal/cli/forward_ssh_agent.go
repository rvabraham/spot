package cli

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"

	"github.com/spf13/cobra"
)

// ? The fixture can validate the request but has no per-session agent socket.
func (t *endpoint) newForwardSSHAgentCommand() *cobra.Command {
	var scope scopeOptions
	var socket string
	cmd := &cobra.Command{Use: "ssh-agent", Args: cobra.NoArgs, RunE: func(cmd *cobra.Command, _ []string) error {
		if runtime.GOOS == "windows" {
			return errors.New("SSH agent forwarding is not supported on Windows")
		}
		if socket == "" {
			socket = os.Getenv("SSH_AUTH_SOCK")
		}
		if !filepath.IsAbs(socket) {
			return errors.New("SSH_AUTH_SOCK or --agent must name an absolute Unix socket")
		}
		info, err := os.Stat(socket)
		if err != nil {
			return err
		}
		if info.Mode()&os.ModeSocket == 0 {
			return errors.New("--agent must name a Unix socket")
		}
		if err := scope.validate(); err != nil {
			return err
		}
		return errors.New("this fixture does not expose a session SSH agent socket")
	}}
	scopeFlags(cmd, &scope)
	cmd.Flags().StringVar(&socket, "agent", "", "forward the agent at PATH")
	return cmd
}
