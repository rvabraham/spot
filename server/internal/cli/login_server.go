package cli

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/rvabraham/spot/server/internal/loginbroker"
	"github.com/spf13/cobra"
	"github.com/spf13/pflag"
)

type loginServerOptions struct {
	listen                                  string
	extraEndpoints                          []string
	allowAnonymous                          bool
	tailscaledSocket, accounts, runtimeRoot string
	format                                  logFormat
	pam                                     bool
	pamService                              string
}

func newLoginServerCommand() *cobra.Command {
	var opts loginServerOptions
	cmd := &cobra.Command{Use: "login-server", Args: cobra.NoArgs, RunE: func(cmd *cobra.Command, _ []string) error {
		root := opts.resolvedRuntimeRoot()
		if !filepath.IsAbs(root) {
			return errors.New("login-server runtime root must be absolute")
		}
		socket := filepath.Join(root, "login-server.sock")
		if opts.listen != "" {
			path, ok := strings.CutPrefix(opts.listen, "unix://")
			if !ok || !filepath.IsAbs(path) || filepath.Clean(path) != path {
				return errors.New("login-server requires a clean absolute Unix socket for its primary listener")
			}
			socket = path
		}
		if opts.tailscaledSocket != "" {
			return errors.New("login-server does not support a tailscaled LocalAPI socket")
		}
		policy := opts.accounts
		if policy == "" {
			policy = "/etc/spot/accounts.jsonc"
		}
		logger := newServerLogger(cmd.ErrOrStderr(), opts.format, "")
		return loginbroker.Run(cmd.Context(), loginbroker.Options{
			Socket: socket, RuntimeRoot: root, Policy: policy, PAMService: opts.pamService,
			DisablePAM: !opts.pam, ExtraListeners: opts.extraEndpoints, AllowAnonymous: opts.allowAnonymous,
		}, logger)
	}}
	flags := cmd.Flags()
	flags.StringVar(&opts.listen, "listen", "", "listen on the root-only Unix endpoint")
	flags.StringArrayVar(&opts.extraEndpoints, "extra-listen", nil, "listen on additional endpoints")
	flags.BoolVar(&opts.allowAnonymous, "allow-anonymous", false, "admit anonymous callers")
	flags.StringVar(&opts.tailscaledSocket, "tailscaled-socket", "", "use the tailscaled LocalAPI socket")
	flags.StringVar(&opts.accounts, "accounts", "", "read the accounts policy")
	flags.StringVar(&opts.runtimeRoot, "runtime-root", "", "store sockets below DIR")
	flags.Var(&opts.format, "log-format", "write text or JSON logs")
	opts.pamFlags(flags)
	return cmd
}

func (opts *loginServerOptions) pamFlags(flags *pflag.FlagSet) {
	flags.BoolVar(&opts.pam, "pam", true, "open PAM sessions and run account checks")
	flags.StringVar(&opts.pamService, "pam-service", "spot-login-server", "use the named PAM policy")
}

func (opts loginServerOptions) resolvedRuntimeRoot() string {
	if opts.runtimeRoot != "" {
		return opts.runtimeRoot
	}
	if root := os.Getenv("SPOT_RUNTIME_DIR"); root != "" {
		return root
	}
	if runtime.GOOS == "freebsd" {
		return "/var/run/spot"
	}
	return "/run/spot"
}
