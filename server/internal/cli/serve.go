package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/rvabraham/spot/server/blocks/onboarding"
	"github.com/rvabraham/spot/server/blocks/terminal"
	"github.com/rvabraham/spot/server/internal/cgroup"
	"github.com/rvabraham/spot/server/internal/devicepair"
	"github.com/rvabraham/spot/server/internal/devicepolicy"
	"github.com/rvabraham/spot/server/internal/localendpoint"
	"github.com/rvabraham/spot/server/internal/script"
	control "github.com/rvabraham/spot/server/internal/server/http"
	"github.com/rvabraham/spot/server/internal/server/persist"
	"github.com/rvabraham/spot/server/internal/session"
	"github.com/rvabraham/spot/server/internal/tailnet"
	"github.com/spf13/cobra"
)

type serverRunOptions struct {
	listen, stateDir string
	config           string
	restore          bool
	filesystem       bool
	noFS             bool
	mode             socketMode
	format           logFormat
	level            logLevel
	limits           serverLimits
	listeners        serverListeners
	exitEmpty        bool
	logMax           logSize
	apiRevision      int
	backends         serverBackendFlags
}

func newServerRunCommand() *cobra.Command {
	opts := serverRunOptions{mode: 0600}
	cmd := &cobra.Command{Use: "run", Args: cobra.NoArgs, RunE: func(cmd *cobra.Command, _ []string) error {
		if err := opts.backends.validate(cmd, false); err != nil {
			return err
		}
		opts.backends.configureListeners(&opts.listeners)
		if err := opts.backends.checkAvailable(cmd); err != nil {
			return err
		}
		if opts.apiRevision != control.Revision && opts.apiRevision != control.PreviewRevision {
			return fmt.Errorf("unsupported control API revision %d", opts.apiRevision)
		}
		socket, stateDir, err := opts.lifecycleConfig()
		if err != nil {
			return err
		}
		if runtime.GOOS == "darwin" && opts.stateDir == "" && stateDir != "" {
			if err := os.MkdirAll(stateDir, 0700); err != nil {
				return err
			}
		}
		if opts.listeners.tailscale && opts.listeners.tailscaleKey != "" {
			key, err := readTailscaleAuthKey(cmd.InOrStdin(), opts.listeners.tailscaleKey)
			if err != nil {
				return err
			}
			opts.listeners.tailnet.AuthKey = key
		}
		level := opts.level
		if verbose, _ := cmd.Flags().GetCount("verbose"); verbose > 0 && !cmd.Flags().Changed("log-level") {
			level = "debug"
		}
		return runServer(cmd.Context(), socket, stateDir, os.FileMode(opts.mode), newServerLogger(limitLog(cmd.ErrOrStderr(), opts.logMax), opts.format, level), opts.filesystem && !opts.noFS, opts.config, opts.limits, opts.listeners, opts.exitEmpty, opts.apiRevision)
	}}
	addServerRunFlags(cmd, &opts.listen, &opts.stateDir, &opts.restore, &opts.format, &opts.level)
	socketModeFlag(cmd, &opts.mode)
	addServerLimitFlags(cmd, &opts.limits)
	addServerListenerFlags(cmd, &opts.listeners)
	opts.backends.addFlags(cmd)
	cmd.Flags().BoolVar(&opts.exitEmpty, "exit-empty", false, "stop after the last session and client leave")
	cmd.Flags().Var(&opts.logMax, "log-max-size", "maximum size of a regular stderr log (0 disables)")
	cmd.Flags().BoolVar(&opts.filesystem, "fixture-filesystem", false, "enable filesystem transfers with the server user's file permissions")
	cmd.Flags().BoolVar(&opts.noFS, "no-fs", false, "disable filesystem transfers")
	cmd.Flags().StringVar(&opts.config, "config", "", "read configuration from PATH")
	cmd.Flags().IntVar(&opts.apiRevision, "api-revision", control.PreviewRevision, "advertise the Stable (31) or Preview (57) control API revision")
	return cmd
}

// ? Native lifecycle configuration also supports non-Unix listeners.
func (opts serverRunOptions) lifecycleConfig() (socket, stateDir string, err error) {
	if runtime.GOOS == "windows" {
		endpoint, err := resolveLocalEndpoint(opts.listen)
		if err != nil {
			return "", "", err
		}
		if endpoint.Network != "npipe" {
			return "", "", errors.New("server run requires a named pipe on Windows")
		}
		if !opts.restore {
			return endpoint.String(), "", nil
		}
		stateDir, err := windowsServerState(endpoint, opts.stateDir)
		return endpoint.String(), stateDir, err
	}
	if opts.listen == "" && runtime.GOOS == "linux" {
		socket, err = linuxPersonalSocket()
		if err != nil {
			return "", "", err
		}
		if err := os.MkdirAll(filepath.Dir(socket), 0700); err != nil {
			return "", "", err
		}
		if opts.restore && opts.stateDir == "" {
			opts.stateDir, err = serverStateRoot("")
			if err != nil {
				return "", "", err
			}
			if err := os.MkdirAll(opts.stateDir, 0700); err != nil {
				return "", "", err
			}
		}
		opts.listen = "unix://" + socket
	}
	endpoint, err := localendpoint.Parse(opts.listen)
	if err != nil || endpoint.Network != "unix" {
		return "", "", errors.New("server run requires an explicit --listen unix:// socket")
	}
	socket = endpoint.Address
	if !opts.restore {
		return socket, "", nil
	}
	if runtime.GOOS == "darwin" && opts.stateDir == "" {
		stateDir, err := serverStateRoot("")
		return socket, stateDir, err
	}
	if !filepath.IsAbs(opts.stateDir) {
		return "", "", errors.New("server run: --restore requires an explicit absolute --state-dir")
	}
	return socket, opts.stateDir, nil
}

func (opts serverRunOptions) resolvedConfigPath() (string, error) {
	return script.ConfigPath()
}

func serverStateRoot(dir string) (string, error) {
	if dir != "" {
		if !filepath.IsAbs(dir) {
			return "", errors.New("state root must be absolute")
		}
		return dir, nil
	}
	root := os.Getenv("XDG_STATE_HOME")
	if root == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", err
		}
		switch runtime.GOOS {
		case "darwin":
			root = filepath.Join(home, "Library", "Application Support")
		case "windows":
			root, err = os.UserConfigDir()
			if err != nil {
				return "", err
			}
		default:
			root = filepath.Join(home, ".local", "state")
		}
	}
	if !filepath.IsAbs(root) {
		return "", errors.New("state root must be absolute")
	}
	return filepath.Join(root, "spot"), nil
}

func newServerFactory(stop context.CancelFunc, revision int, terminalCreator session.Option, options ...session.Option) func() (*control.SessionControl, control.Control, error) {
	return func() (*control.SessionControl, control.Control, error) {
		store, handler, err := control.NewSessionControlRevision(func(*http.Request) bool { return true }, revision, append(options,
			terminalCreator, control.OnboardingCreator(), session.WithSnapshotDecoder(validateBlockSnapshot))...)
		if err == nil {
			store.EnableStop(stop)
		}
		return store, handler, err
	}
}

func validateBlockSnapshot(ctx context.Context, data []byte) error {
	if terminal.IsSavedState(data) {
		_, err := terminal.ReadSavedState(data)
		return err
	}
	if control.IsPluginSnapshot(data) {
		return nil
	}
	return onboarding.ValidateSnapshot(ctx, data)
}

// ? Only flags that the foreground fixture can honor are registered here.
func addServerRunFlags(cmd *cobra.Command, listen, stateDir *string, restore *bool, format *logFormat, level *logLevel) {
	cmd.Flags().StringVar(listen, "listen", "", "listen on a local Unix socket or Windows named pipe")
	cmd.Flags().BoolVar(restore, "restore", true, "restore saved sessions")
	cmd.Flags().StringVar(stateDir, "state-dir", "", "store fixture state in an existing private directory")
	cmd.Flags().Var(format, "log-format", "write server logs as text or json")
	cmd.Flags().Var(level, "log-level", "log at debug, info, warn, or error (default info)")
}

type logFormat string

func (f *logFormat) Set(value string) error {
	switch value {
	case "text", "json":
		*f = logFormat(value)
		return nil
	default:
		return fmt.Errorf("invalid log format %q (want text or json)", value)
	}
}

func (f *logFormat) String() string {
	if f == nil || *f == "" {
		return "text"
	}
	return string(*f)
}

func (f *logFormat) Type() string { return "format" }

type logLevel string

func (l *logLevel) Set(value string) error {
	switch normalized := strings.ToLower(value); normalized {
	case "debug", "info", "warn", "error":
		*l = logLevel(normalized)
		return nil
	default:
		return fmt.Errorf("invalid log level %q (want debug, info, warn, or error)", value)
	}
}

func (l *logLevel) String() string {
	if l == nil {
		return ""
	}
	return string(*l)
}

func (l *logLevel) Type() string { return "level" }

// ? The fixture uses slog instead of the native logger and log-file handling.
func newServerLogger(out io.Writer, format logFormat, level logLevel) *slog.Logger {
	var minimum slog.Level
	if level != "" {
		_ = minimum.UnmarshalText([]byte(level))
	}
	options := &slog.HandlerOptions{Level: minimum}
	if format == "json" {
		return slog.New(slog.NewJSONHandler(out, options))
	}
	return slog.New(slog.NewTextHandler(out, options))
}

func requirePrivateDirectory(path string) error {
	dir, err := os.Stat(path)
	if err != nil {
		return err
	}
	if !dir.IsDir() || runtime.GOOS != "windows" && dir.Mode().Perm() != 0700 {
		return fmt.Errorf("server run requires a private directory (mode 0700): %s", path)
	}
	return nil
}

func requireSocketDirectory(path string, mode os.FileMode) error {
	if mode&0060 != 0 {
		info, err := os.Stat(path)
		if err == nil && info.IsDir() && info.Mode().Perm() == 0750 {
			return nil
		}
	}
	return requirePrivateDirectory(path)
}

// ? Foreground-only Unix fixture with JSON state, no plugin discovery.
type serverLimits struct {
	sessions, blocks, windows, panes uint
}

func addServerLimitFlags(cmd *cobra.Command, l *serverLimits) {
	cmd.Flags().UintVar(&l.sessions, "max-sessions", 64, "maximum sessions (0 for no limit)")
	cmd.Flags().UintVar(&l.blocks, "max-blocks", 1024, "maximum blocks across sessions (0 for no limit)")
	cmd.Flags().UintVar(&l.windows, "max-windows", 64, "maximum windows per session (0 for no limit)")
	cmd.Flags().UintVar(&l.panes, "max-panes", 64, "maximum panes per window (0 for no limit)")
}

func runServer(ctx context.Context, socket, stateDir string, mode os.FileMode, logger *slog.Logger, filesystem bool, config string, limits serverLimits, listen serverListeners, exitEmpty bool, revision int) error {
	ctx, stop := signal.NotifyContext(ctx, os.Interrupt, syscall.SIGTERM)
	defer stop()
	return runServerContext(ctx, socket, stateDir, mode, logger, filesystem, config, limits, listen, exitEmpty, revision)
}

func runServerContext(ctx context.Context, socket, stateDir string, mode os.FileMode, logger *slog.Logger, filesystem bool, config string, limits serverLimits, listen serverListeners, exitEmpty bool, revision int) error {
	endpoint := localendpoint.Endpoint{Network: "unix", Address: socket}
	if runtime.GOOS == "windows" {
		var err error
		endpoint, err = localendpoint.Parse(socket)
		if err != nil {
			return err
		}
	} else {
		if err := requireSocketDirectory(filepath.Dir(socket), mode); err != nil {
			return err
		}
	}
	if stateDir != "" {
		if err := requirePrivateDirectory(stateDir); err != nil {
			return err
		}
	}
	listener, err := endpoint.ActivatedListener()
	if err != nil {
		return err
	}
	if listener != nil {
		defer listener.Close()
	}
	ctx, stop := context.WithCancel(ctx)
	defer stop()
	var options []session.Option
	toInt := func(n uint) int { return int(min(n, ^uint(0)>>1)) }
	options = append(options, control.TunnelCreator(),
		session.WithBlockLimiter(session.NewBlockLimiter(toInt(limits.blocks))),
		session.WithMaxWindowsPerSession(toInt(limits.windows)),
		session.WithMaxPanesPerWindow(toInt(limits.panes)))
	if filesystem {
		root := filepath.Dir(endpoint.Address)
		if endpoint.Network == "npipe" {
			var err error
			root, err = os.UserHomeDir()
			if err != nil {
				return err
			}
		}
		options = append(options, control.FilesystemCreator(root))
	}
	creator := new(terminal.Creator)
	creator.StateDir, creator.ResumeLogger = stateDir, logger
	creator.RexExecutable, _ = os.Executable()
	if root, ok := os.LookupEnv("SPOT_CGROUP_DELEGATED"); ok {
		if err := os.Unsetenv("SPOT_CGROUP_DELEGATED"); err != nil {
			return err
		}
		if runtime.GOOS == "linux" {
			manager, err := cgroup.OpenDelegated(root)
			if err != nil {
				logger.Warn("terminal cgroup setup failed", "error", err)
			} else {
				creator.Cgroups = manager
			}
		}
	}
	store, handler, err := newServerFactory(stop, revision, control.TerminalCreatorWithConfig(creator), options...)()
	if err != nil {
		return err
	}
	defer store.Close()
	creator.ResumePolicy = store.ProgramResumePolicy
	creator.SubscribeResumePolicy = store.SubscribeProgramResumePolicy
	store.SetMaxSessions(limits.sessions)
	store.SetExitEmpty(exitEmpty)
	if runtime.GOOS == "linux" || runtime.GOOS == "darwin" {
		policy := currentDevicePolicy()
		disabled := listen.applyDevicePolicy(policy, logger)
		if revision == control.PreviewRevision {
			handler.Features = []string{"device_policy"}
			installPolicyStatus(&handler, policy, disabled)
		}
	}
	handler.OriginPatterns = listen.origins
	handler.FilterOrigins = func(patterns []string) []string { return devicepolicy.Current().FilterOrigins(patterns) }
	handler.ObserveOpen = func(ctx context.Context) {
		logger.InfoContext(ctx, "control opened", "endpoint", socket, "transport", "control", "protocol", "rex.control.v1")
	}
	handler.ObserveRequest = func(method string, elapsed time.Duration) {
		logger.Info("API request completed", "netapi_method", method, "duration", elapsed, "endpoint", socket, "transport", "control", "protocol", "rex.control.v1")
	}
	handler.Authorize = func(r *http.Request) bool {
		if control.HasTailnetPrincipal(r.Context()) {
			return true
		}
		if _, ok := devicepair.Principal(r.Context()); ok {
			return true
		}
		addr, _ := r.Context().Value(http.LocalAddrContextKey).(net.Addr)
		if addr != nil && (addr.Network() == "unix" || addr.Network() == "pipe") {
			return true
		}
		peer, _, err := net.SplitHostPort(r.RemoteAddr)
		return listen.anonymous && err == nil && net.ParseIP(peer).IsLoopback() && devicepolicy.Current().AllowAnonymous() == nil
	}
	netState, err := serverStateRoot(stateDir)
	if err != nil {
		return err
	}
	pairedHandler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		name, _ := devicepair.Principal(r.Context())
		handler.ServeHTTP(w, r.WithContext(control.SetPairedPrincipal(r.Context(), name)))
	})
	pairing, err := devicepair.New(ctx, netState, endpoint.String(), pairedHandler, func() error { return devicepolicy.Current().AllowPairing() })
	if err != nil {
		return err
	}
	store.SetPairingController(pairing)
	tailnetController := tailnet.New(netState, listen.tailnet, handler, logger, func() error { return devicepolicy.Current().AllowTailscale() })
	store.SetTailscaleController(tailnetController)
	defer tailnetController.TailscaleDisable(context.Background())
	if config != "" {
		store.SetConfigPath(filepath.Abs(config))
	}
	hostID := legacyServerHostID()
	if runtime.GOOS == "darwin" {
		persisted, err := persistServerIdentity(netState)
		if err != nil {
			return err
		}
		store.SetLocalStatus(endpoint, persisted, hostID)
	} else {
		store.SetLocalStatus(endpoint, hostID)
	}
	if _, err := handler.Methods["server.config_reload"](ctx, nil); err != nil {
		return err
	}
	if err := store.LoadPlugins(ctx, stateDir, logger); err != nil {
		return err
	}
	var state *persist.FixtureStore
	removeSocket := false
	defer func() {
		if state != nil {
			_ = state.Close()
		}
		if removeSocket {
			_ = os.Remove(socket)
		}
	}()
	if stateDir != "" {
		state, err = persist.OpenFixtureStore(stateDir)
		if err != nil {
			return err
		}
		records, err := state.Load()
		if err != nil {
			return err
		}
		creator.RestoringServerState = true
		err = store.RestoreRecords(ctx, records)
		creator.RestoringServerState = false
		if err != nil {
			return err
		}
	}
	if listener == nil {
		listener, err = endpoint.Listen(mode)
		if err != nil {
			return err
		}
		defer listener.Close()
		removeSocket = endpoint.Network == "unix"
	}
	if unix, ok := listener.(*net.UnixListener); ok {
		unix.SetUnlinkOnClose(false)
	}
	listeners := []net.Listener{listener}
	for _, endpoint := range listen.extra {
		ln, err := listenExtra(endpoint, mode)
		if err != nil {
			return err
		}
		defer ln.Close()
		listeners = append(listeners, ln)
		store.AddListenerStatus(endpoint, ln.Addr(), listen.anonymous)
	}
	if err := notifySystemdReady(); err != nil {
		return err
	}
	printListening(logger, socket)
	var mu sync.Mutex
	var handlers sync.WaitGroup
	stopping := false
	server := &http.Server{
		Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			mu.Lock()
			if stopping {
				mu.Unlock()
				http.Error(w, "server is stopping", http.StatusServiceUnavailable)
				return
			}
			handlers.Add(1)
			mu.Unlock()
			defer handlers.Done()
			if r.URL.Path == "/api/tailnet/dial" {
				store.TailnetDial(w, r)
				return
			}
			handler.ServeHTTP(w, control.WithBrokerPrincipal(r))
		}),
		ReadHeaderTimeout: 5 * time.Second,
		BaseContext:       func(net.Listener) context.Context { return ctx },
		ConnContext:       control.SetPeerPrincipal,
		ErrorLog:          slog.NewLogLogger(logger.Handler(), slog.LevelError),
	}
	defer server.Close()
	served := make(chan error, len(listeners))
	for _, ln := range listeners {
		go func() { served <- server.Serve(ln) }()
	}
	if err := localendpoint.NotifyReady(); err != nil {
		return err
	}
	if listen.tailscale {
		if _, err := tailnetController.TailscaleEnable(ctx, listen.tailnet); err != nil {
			logger.Warn("Tailscale could not be enabled", "error", err)
		}
	}
	pairingDone := make(chan struct{})
	go func() {
		defer close(pairingDone)
		pairing.Run()
	}()
	defer func() {
		stop()
		<-pairingDone
	}()
	select {
	case err := <-served:
		return err
	case <-ctx.Done():
		mu.Lock()
		stopping = true
		mu.Unlock()
		_ = server.Close()
		_, _ = tailnetController.TailscaleDisable(context.Background())
		handlers.Wait()
		if state != nil {
			saveCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			records, err := store.Records(saveCtx)
			if err != nil {
				return err
			}
			return state.Save(records)
		}
		return nil
	}
}

func printListening(logger *slog.Logger, socket string) {
	logger.Debug("starting local listener", "socket", socket)
	logger.Info("Spot server ready", "socket", socket)
}
