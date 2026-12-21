package cli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/rvabraham/spot/server/internal/localendpoint"
	control "github.com/rvabraham/spot/server/internal/server/http"
	"github.com/rvabraham/spot/server/internal/server/persist"
	"github.com/spf13/cobra"
)

func (t *endpoint) newServerStopCommand() *cobra.Command {
	var ifIdle, discard bool
	var stateDir string
	cmd := &cobra.Command{Use: "stop", Args: cobra.NoArgs, RunE: func(cmd *cobra.Command, _ []string) error {
		return t.serverStop(cmd, ifIdle, discard, stateDir)
	}}
	cmd.Flags().BoolVar(&ifIdle, "if-idle", false, "stop only if the server has no sessions and no other connected clients")
	cmd.Flags().BoolVar(&discard, "discard", false, "delete the saved sessions once the server has stopped")
	cmd.Flags().StringVar(&stateDir, "state-dir", "", "find the saved sessions for --discard below DIR")
	return cmd
}

func (t *endpoint) serverStop(cmd *cobra.Command, ifIdle, discard bool, stateDir string) error {
	endpoint := t.server
	if endpoint == "" {
		endpoint = os.Getenv("SPOT_SERVER")
	}
	local, err := resolveLocalEndpoint(endpoint)
	if err != nil {
		return errors.New("server stop requires an explicit local unix:// socket")
	}
	if discard {
		if local.Network == "npipe" {
			stateDir, err = windowsServerState(local, stateDir)
			if err != nil {
				return withExitStatus(1, err)
			}
		} else if runtime.GOOS == "darwin" {
			stateDir, _, err = macOSServerPaths(local, stateDir)
			if err != nil {
				return err
			}
		}
		stateDir, err = t.serverStateDir(stateDir)
		if err != nil {
			return withExitStatus(1, err)
		}
	}
	ctx, cancel := context.WithTimeout(cmd.Context(), t.timeout)
	defer cancel()
	managed := systemdOwnsSocket(ctx, local.Address)
	payload := json.RawMessage(`{}`)
	if ifIdle {
		payload = json.RawMessage(`{"if_idle":true}`)
	}
	stopped := true
	if managed {
		pid, err := systemdMainPID(ctx)
		if err != nil {
			return err
		}
		stopped = pid != 0
	}
	if stopped {
		_, err = control.CallLocalAttached(ctx, local, "", "server.stop", payload)
		stopped = err == nil
	}
	if discard && (err == nil || missingServerSocket(err)) {
		return withExitStatus(1, t.discardWhileStopped(ctx, cmd, local, stateDir, stopped, managed))
	}
	if err == nil {
		if runtime.GOOS == "darwin" {
			if err := waitMacOSServerStopped(ctx, local); err != nil {
				cmd.PrintErrln("Error:", err)
				return withExitStatus(1, err)
			}
			_, err := fmt.Fprintln(cmd.OutOrStdout(), "Spot server stopped.")
			return err
		}
		if stopped {
			if err := waitServerStopped(ctx, local, managed); err != nil {
				return withExitStatus(1, err)
			}
		}
		if managed {
			message := "No Spot server was running"
			if stopped {
				message = "Spot server stopped."
			}
			_, err := fmt.Fprintln(cmd.OutOrStdout(), message)
			return err
		}
		return nil
	}
	if runtime.GOOS == "darwin" && macOSServerNotRunning(err) {
		err = fmt.Errorf("spot server is not running\n%w", err)
	}
	if err := serverStopError(err); err != nil {
		cmd.PrintErrln("Error:", err)
		return err
	}
	return nil
}

func waitMacOSServerStopped(ctx context.Context, endpoint localendpoint.Endpoint) error {
	if err := waitServerStopped(ctx, endpoint, false); err != nil {
		return err
	}
	return removeStoppedLaunchdServer(ctx, endpoint.String())
}

func systemdOwnsSocket(ctx context.Context, socket string) bool {
	root := os.Getenv("XDG_RUNTIME_DIR")
	return runtime.GOOS == "linux" && filepath.IsAbs(root) &&
		socket == filepath.Join(root, "spot", "server.sock") &&
		exec.CommandContext(ctx, "systemctl", "--user", "is-active", "--quiet", "spot.socket").Run() == nil
}

func systemdMainPID(ctx context.Context) (int, error) {
	out, err := exec.CommandContext(ctx, "systemctl", "--user", "show", "--property=MainPID", "--value", "spot.service").Output()
	if err != nil {
		return 0, fmt.Errorf("query spot.service: %w", err)
	}
	pid, err := strconv.Atoi(strings.TrimSpace(string(out)))
	if err != nil || pid < 0 {
		return 0, fmt.Errorf("invalid spot.service PID %q", strings.TrimSpace(string(out)))
	}
	return pid, nil
}

func waitServerStopped(ctx context.Context, endpoint localendpoint.Endpoint, managed bool) error {
	for {
		if managed {
			pid, err := systemdMainPID(ctx)
			if err != nil {
				return err
			}
			if pid == 0 {
				return nil
			}
		} else if endpoint.Network == "npipe" {
			probe, cancel := context.WithTimeout(ctx, 10*time.Millisecond)
			conn, err := endpoint.Dial(probe)
			cancel()
			if missingServerSocket(err) {
				return nil
			}
			if err == nil {
				_ = conn.Close()
			} else if !errors.Is(err, context.DeadlineExceeded) {
				return err
			}
		} else {
			if _, err := os.Lstat(endpoint.Address); errors.Is(err, os.ErrNotExist) {
				return nil
			} else if err != nil {
				return err
			}
		}
		select {
		case <-ctx.Done():
			return fmt.Errorf("waiting for server to stop: %w", ctx.Err())
		case <-time.After(10 * time.Millisecond):
		}
	}
}

func missingServerSocket(err error) bool {
	var op *net.OpError
	return errors.As(err, &op) && op.Op == "dial" && (errors.Is(op, os.ErrNotExist) || errors.Is(op, syscall.ECONNREFUSED))
}

func macOSServerNotRunning(err error) bool {
	var op *net.OpError
	return missingServerSocket(err) || errors.As(err, &op) && op.Op == "dial" && op.Net == "unix" && errors.Is(op, syscall.ENOTSOCK)
}

func (t *endpoint) serverStateDir(dir string) (string, error) {
	if dir == "" && t.isLinuxPersonalServer() {
		var err error
		dir, err = serverStateRoot("")
		if err != nil {
			return "", err
		}
	}
	if !filepath.IsAbs(dir) {
		return "", errors.New("server stop: --discard requires an explicit absolute --state-dir")
	}
	if err := requirePrivateDirectory(dir); err != nil {
		return "", err
	}
	return dir, nil
}

func (t *endpoint) discardWhileStopped(ctx context.Context, cmd *cobra.Command, endpoint localendpoint.Endpoint, stateDir string, stopped, managed bool) error {
	// ? The fixture uses the persistence lock and removes its JSON record,
	// not the native snapshot directory guarded by the launcher.
	if stopped {
		wait := func(ctx context.Context, endpoint localendpoint.Endpoint) error {
			return waitServerStopped(ctx, endpoint, managed)
		}
		if runtime.GOOS == "darwin" {
			wait = waitMacOSServerStopped
		}
		if err := wait(ctx, endpoint); err != nil {
			return err
		}
	}
	var state *persist.FixtureStore
	for {
		var err error
		state, err = persist.OpenFixtureStore(stateDir)
		if err == nil {
			break
		}
		if !stopped || !errors.Is(err, syscall.EWOULDBLOCK) {
			return err
		}
		select {
		case <-ctx.Done():
			return fmt.Errorf("waiting for server state: %w", ctx.Err())
		case <-time.After(10 * time.Millisecond):
		}
	}
	defer state.Close()
	if !managed {
		conn, err := endpoint.Dial(ctx)
		if err == nil {
			_ = conn.Close()
			return errors.New("a server started before the saved sessions could be deleted, so nothing was deleted. Run spot server stop --discard again")
		}
		if !missingServerSocket(err) && !errors.Is(err, syscall.ENOENT) && !errors.Is(err, syscall.ECONNREFUSED) {
			return err
		}
	}
	deleted, err := state.Discard()
	if err != nil {
		return err
	}
	message := "No Spot server was running"
	if stopped {
		message = "Spot server stopped"
	}
	if deleted {
		_, err = fmt.Fprintln(cmd.OutOrStdout(), message+". Deleted its saved sessions.")
	} else {
		_, err = fmt.Fprintf(cmd.OutOrStdout(), "%s, and there were no saved sessions in %s.\n", message, stateDir)
	}
	return err
}

func serverStopError(err error) error {
	if err == nil {
		return nil
	}
	// ? The fixture preserves the status prefix in the transmitted error text.
	code, _, _ := strings.Cut(err.Error(), ":")
	switch code {
	case "conflict":
		return withExitStatus(1, fmt.Errorf("%w, so it was not stopped", err))
	case "method_not_found", "revision_too_low":
		return withExitStatus(4, errors.New("the server is too old for --if-idle, so it was not stopped"))
	default:
		return withExitStatus(1, err)
	}
}
