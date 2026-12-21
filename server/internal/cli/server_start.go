package cli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"time"

	control "github.com/rvabraham/spot/server/internal/server/http"
	"github.com/spf13/cobra"
)

type serverStartOptions struct {
	stateDir      string
	config        string
	restore, json bool
	elevated      bool
	mode          socketMode
	format        logFormat
	level         logLevel
	env           []string
	limits        serverLimits
	listeners     serverListeners
	logMax        logSize
	backends      serverBackendFlags
}

func defaultServerStartOptions() serverStartOptions {
	return serverStartOptions{restore: true, mode: 0600, logMax: 50 << 20}
}

func (t *endpoint) newServerStartCommand() *cobra.Command {
	opts := defaultServerStartOptions()
	cmd := &cobra.Command{Use: "start", Args: cobra.NoArgs, RunE: func(cmd *cobra.Command, _ []string) error {
		return t.serverStart(cmd, opts)
	}}
	addServerStartFlags(cmd, &opts)
	return cmd
}

func addServerStartFlags(cmd *cobra.Command, opts *serverStartOptions) {
	cmd.Flags().StringVar(&opts.stateDir, "state-dir", "", "store persistent server state below DIR")
	cmd.Flags().StringVar(&opts.config, "config", "", "read configuration from PATH")
	cmd.Flags().BoolVar(&opts.restore, "restore", opts.restore, "restore saved sessions")
	cmd.Flags().Var(&opts.format, "log-format", "write logs as text or json")
	cmd.Flags().Var(&opts.level, "log-level", "log at debug, info, warn, or error")
	cmd.Flags().StringArrayVar(&opts.env, "env", nil, "pass NAME or NAME=VALUE to a new server")
	cmd.Flags().BoolVar(&opts.json, "json", false, "output server information as JSON")
	cmd.Flags().BoolVar(&opts.elevated, "elevated", false, "keep administrator rights (Windows only)")
	socketModeFlag(cmd, &opts.mode)
	addServerLimitFlags(cmd, &opts.limits)
	addServerListenerFlags(cmd, &opts.listeners)
	opts.backends.addFlags(cmd)
	cmd.Flags().Var(&opts.logMax, "log-max-size", "maximum detached log size (0 disables)")
}

var serverEnvName = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)

func (opts serverStartOptions) validate() error {
	if !filepath.IsAbs(opts.stateDir) {
		return errors.New("server start requires an explicit absolute --state-dir")
	}
	for _, entry := range opts.env {
		name, _, _ := strings.Cut(entry, "=")
		if !serverEnvName.MatchString(name) || strings.ContainsRune(entry, 0) {
			return errors.New("--env: expected NAME or NAME=VALUE")
		}
	}
	return nil
}

func writeUnappliedEnvWarning(out io.Writer, env []string) error {
	if len(env) == 0 {
		return nil
	}
	names := make([]string, len(env))
	for i, entry := range env {
		names[i], _, _ = strings.Cut(entry, "=")
	}
	_, err := fmt.Fprintf(out, "warning: --env %s did not apply, because this command did not start the server. A running server keeps the environment it started with. Stop it with spot server stop and run this command again. If a service manager such as systemd starts the server, set the variables in its service instead.\n", strings.Join(names, ", "))
	return err
}

// ? The fixture does not delegate to service managers or discover a default socket.
func (t *endpoint) serverStart(cmd *cobra.Command, opts serverStartOptions) error {
	if err := opts.backends.validate(cmd, true); err != nil {
		return err
	}
	if opts.elevated {
		if runtime.GOOS != "windows" {
			return errors.New("--elevated is for Windows only. A Spot server here always runs with the rights of the user who starts it")
		}
		return errors.New("elevated Spot server start is not implemented")
	}
	if err := opts.validate(); err != nil {
		return err
	}
	if err := t.refuseHostLabel(); err != nil {
		return err
	}
	address := t.server
	if address == "" {
		address = os.Getenv("SPOT_SERVER")
	}
	socket, ok := strings.CutPrefix(address, "unix://")
	if !ok || !filepath.IsAbs(socket) {
		return errors.New("server start requires an explicit local unix:// socket")
	}
	for _, path := range []string{filepath.Dir(socket), opts.stateDir} {
		if err := requirePrivateDirectory(path); err != nil {
			return err
		}
	}
	ctx, cancel := context.WithTimeout(cmd.Context(), t.timeout)
	defer cancel()
	readStatus := func() (json.RawMessage, error) { return control.CallUnix(ctx, socket, "server.status", nil) }
	raw, err := readStatus()
	started := missingServerSocket(err)
	if err != nil {
		if !started {
			return err
		}
		if err := opts.backends.checkAvailable(cmd); err != nil {
			return err
		}
		raw, err = startServerAndReadStatus(ctx, socket, opts)
		if err != nil {
			return err
		}
	}
	if !started {
		if err := writeUnappliedEnvWarning(cmd.ErrOrStderr(), opts.env); err != nil {
			return err
		}
	}
	if opts.json {
		var report map[string]any
		if err := json.Unmarshal(raw, &report); err != nil {
			return err
		}
		if report == nil {
			return errors.New("missing server status")
		}
		report["started"] = started
		report["endpoint"] = address
		return json.NewEncoder(cmd.OutOrStdout()).Encode(report)
	}
	var report statusReport
	if err := json.Unmarshal(raw, &report); err != nil {
		return err
	}
	_, err = fmt.Fprintf(cmd.OutOrStdout(), "Spot server running at %s (pid %d)\n", address, report.PID)
	return err
}

func startServerAndReadStatus(ctx context.Context, socket string, opts serverStartOptions) (json.RawMessage, error) {
	child, err := launchFixtureServer(socket, opts)
	if err != nil {
		return nil, err
	}
	done := make(chan error, 1)
	go func() { done <- child.Wait() }()
	tick := time.NewTicker(20 * time.Millisecond)
	defer tick.Stop()
	for {
		select {
		case err := <-done:
			return nil, fmt.Errorf("starting the server: process exited: %v; see %s", err, shellQuote(serverLogPath(opts.stateDir, socket)))
		case <-ctx.Done():
			_ = child.Process.Kill()
			return nil, fmt.Errorf("starting the server: %w", ctx.Err())
		case <-tick.C:
			raw, err := control.CallUnix(ctx, socket, "server.status", nil)
			if err != nil {
				continue
			}
			var report statusReport
			if err := json.Unmarshal(raw, &report); err != nil || report.PID != child.Process.Pid {
				_ = child.Process.Kill()
				return nil, errors.New("starting the server: unexpected server PID")
			}
			return raw, nil
		}
	}
}

func launchFixtureServer(socket string, opts serverStartOptions) (*exec.Cmd, error) {
	exe, err := os.Executable()
	if err != nil {
		return nil, err
	}
	args := []string{"server", "run", "--listen", "unix://" + socket, "--state-dir", opts.stateDir,
		"--restore=" + strconv.FormatBool(opts.restore), "--socket-mode", opts.mode.String(), "--log-format", opts.format.String()}
	for _, flag := range []struct {
		name  string
		value uint
	}{{"max-sessions", opts.limits.sessions}, {"max-blocks", opts.limits.blocks}, {"max-windows", opts.limits.windows}, {"max-panes", opts.limits.panes}} {
		args = append(args, "--"+flag.name, strconv.FormatUint(uint64(flag.value), 10))
	}
	if opts.level != "" {
		args = append(args, "--log-level", opts.level.String())
	}
	args = opts.listeners.appendArgs(args)
	args = append(args, "--log-max-size", opts.logMax.String())
	child := exec.Command(exe, args...)
	if err := detachFixtureServer(child); err != nil {
		return nil, err
	}
	child.Env = os.Environ()
	if opts.config != "" {
		child.Args = append(child.Args, "--config", opts.config)
	}
	for _, entry := range opts.env {
		name, value, assigned := strings.Cut(entry, "=")
		if !assigned {
			var found bool
			value, found = os.LookupEnv(name)
			if !found {
				continue
			}
		}
		child.Env = append(child.Env, name+"="+value)
	}
	logPath := serverLogPath(opts.stateDir, socket)
	if err := os.Mkdir(filepath.Dir(logPath), 0700); err != nil && !errors.Is(err, os.ErrExist) {
		return nil, err
	}
	if err := requirePrivateDirectory(filepath.Dir(logPath)); err != nil {
		return nil, err
	}
	log, err := openDetachedServerLog(logPath)
	if err != nil {
		return nil, err
	}
	defer log.Close()
	child.Stdout, child.Stderr = log, log
	if err := child.Start(); err != nil {
		return nil, err
	}
	return child, nil
}
