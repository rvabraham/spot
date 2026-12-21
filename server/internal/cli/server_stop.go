package cli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"time"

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
	socket, ok := strings.CutPrefix(t.serverEndpoint(), "unix://")
	if !ok || !filepath.IsAbs(socket) {
		return errors.New("server stop requires an explicit local unix:// socket")
	}
	if discard {
		var err error
		stateDir, err = t.serverStateDir(stateDir)
		if err != nil {
			return withExitStatus(1, err)
		}
	}
	ctx, cancel := context.WithTimeout(cmd.Context(), t.timeout)
	defer cancel()
	payload := json.RawMessage(`{}`)
	if ifIdle {
		payload = json.RawMessage(`{"if_idle":true}`)
	}
	_, err := control.CallUnix(ctx, socket, "server.stop", payload)
	if discard && (err == nil || missingServerSocket(err)) {
		stopped := err == nil
		if stopped {
			if err := waitServerStopped(ctx, socket); err != nil {
				return withExitStatus(1, err)
			}
			if err := unloadServerJob(ctx, socket); err != nil {
				return withExitStatus(1, err)
			}
		}
		return withExitStatus(1, t.discardWhileStopped(ctx, cmd, socket, stateDir, stopped))
	}
	if err == nil {
		if err = waitServerStopped(ctx, socket); err == nil {
			err = unloadServerJob(ctx, socket)
		}
		return withExitStatus(1, err)
	}
	if err := serverStopError(err); err != nil {
		cmd.PrintErrln("Error:", err)
		return err
	}
	return nil
}

func waitServerStopped(ctx context.Context, socket string) error {
	for {
		if _, err := os.Lstat(socket); errors.Is(err, os.ErrNotExist) {
			return nil
		} else if err != nil {
			return err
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

func (t *endpoint) serverStateDir(dir string) (string, error) {
	if dir == "" && runtime.GOOS == "darwin" {
		return serverStateRoot("")
	}
	if !filepath.IsAbs(dir) {
		return "", errors.New("server stop: --discard requires an explicit absolute --state-dir")
	}
	if err := requirePrivateDirectory(dir); err != nil {
		return "", err
	}
	return dir, nil
}

func (t *endpoint) discardWhileStopped(ctx context.Context, cmd *cobra.Command, socket, stateDir string, stopped bool) error {
	// ? The fixture uses the persistence lock and removes its JSON record,
	// not the native snapshot directory guarded by the launcher.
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
	conn, err := (&net.Dialer{}).DialContext(ctx, "unix", socket)
	if err == nil {
		_ = conn.Close()
		return errors.New("a server started before the saved sessions could be deleted, so nothing was deleted. Run spot server stop --discard again")
	}
	if !missingServerSocket(err) && !errors.Is(err, syscall.ENOENT) && !errors.Is(err, syscall.ECONNREFUSED) {
		return err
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
