package cli

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"

	"github.com/rvabraham/spot/server/internal/streamrelay"
	"github.com/spf13/cobra"
)

type forwardSpec struct {
	listen, connect string
}

func (t *endpoint) newForwardNewCommand() *cobra.Command {
	var local, remote []string
	var session string
	cmd := &cobra.Command{Use: "new (-L|-R) FORWARD...", Args: cobra.NoArgs, RunE: func(cmd *cobra.Command, _ []string) error {
		return t.forwardNew(cmd, session, local, remote)
	}}
	cmd.Flags().StringArrayVarP(&local, "local", "L", nil, "listen here and connect from the server")
	cmd.Flags().StringArrayVarP(&remote, "remote", "R", nil, "listen on the server and connect from here")
	cmd.Flags().StringVarP(&session, "session", "s", "", "keep the forward in SESSION")
	return cmd
}

func (t *endpoint) forwardNew(cmd *cobra.Command, session string, local, remote []string) error {
	specs := make([]forwardSpec, 0, len(local)+len(remote))
	for _, list := range [][]string{local, remote} {
		for _, value := range list {
			spec, err := parseFixtureForward(value)
			if err != nil {
				return err
			}
			specs = append(specs, spec)
		}
	}
	if len(specs) == 0 {
		return errors.New("at least one -L or -R forward is required")
	}
	return t.forwardRun(cmd, session, specs, func(addr net.Addr) error {
		_, err := fmt.Fprintln(cmd.OutOrStdout(), addr)
		return err
	})
}

// ? Explicit TCP listeners and absolute Unix socket paths are supported.
func parseFixtureForward(value string) (forwardSpec, error) {
	for i, char := range value {
		if char != ':' {
			continue
		}
		listen, connect := value[:i], value[i+1:]
		if filepath.IsAbs(connect) {
			if strings.Contains(connect, ":") {
				continue
			}
		} else {
			host, port, err := net.SplitHostPort(connect)
			if err != nil || host == "" {
				continue
			}
			if _, err := parseTargetPort(port); err != nil {
				continue
			}
		}
		if filepath.IsAbs(listen) && !strings.Contains(listen, ":") {
			return forwardSpec{listen, connect}, nil
		}
		if !strings.Contains(listen, ":") {
			listen = "127.0.0.1:" + listen
		}
		if _, err := netip.ParseAddrPort(listen); err == nil {
			return forwardSpec{listen, connect}, nil
		}
	}
	return forwardSpec{}, fmt.Errorf("invalid forward %q: expected [bind:]port:host:port or an absolute Unix socket", value)
}

// ? Same-machine fixture only. A Unix endpoint establishes that both ends are
// local; it does not provide tunnel blocks, remote relays, or reconnect.
func (t *endpoint) forwardRun(cmd *cobra.Command, session string, specs []forwardSpec, ready func(net.Addr) error) error {
	endpoint, err := resolveLocalEndpoint(t.server)
	if err != nil || endpoint.Network != "unix" {
		return errors.New("fixture forwarding requires an explicit same-machine unix:// endpoint")
	}
	if _, err := t.readServerStatus(cmd); err != nil {
		return err
	}
	if _, err := t.forwardSessionPlan(cmd, session); err != nil {
		return err
	}
	ctx, stop := signal.NotifyContext(cmd.Context(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	var listeners []*streamrelay.Listener
	defer func() {
		for _, l := range listeners {
			_ = l.Close()
		}
	}()
	for _, spec := range specs {
		ln, err := streamrelay.Listen(ctx, forwardNetwork(spec.listen), spec.listen, func(ctx context.Context) (streamrelay.Stream, error) {
			conn, err := (&net.Dialer{}).DialContext(ctx, forwardNetwork(spec.connect), spec.connect)
			if err != nil {
				return nil, err
			}
			stream, ok := conn.(streamrelay.Stream)
			if !ok {
				_ = conn.Close()
				return nil, errors.New("forward connection does not support half-close")
			}
			return stream, nil
		}, 32, t.timeout)
		if err != nil {
			return err
		}
		listeners = append(listeners, ln)
	}
	results := make(chan error, len(listeners))
	for _, ln := range listeners {
		go func() { results <- ln.Serve(ctx) }()
	}
	var failure error
	for _, ln := range listeners {
		if failure = ready(ln.Addr()); failure != nil {
			stop()
			break
		}
	}
	for range listeners {
		if err := <-results; failure == nil && err != nil && !errors.Is(err, context.Canceled) {
			failure = err
		}
		stop()
	}
	return failure
}

// ? Resolve an existing session; the fixture does not create tunnel-owned sessions.
func (t *endpoint) forwardSessionPlan(cmd *cobra.Command, session string) (string, error) {
	if session == "" {
		return "", nil
	}
	ids, err := t.listSessionIDs(cmd, session, false)
	if err != nil {
		return "", err
	}
	return ids[0], nil
}

func forwardNetwork(address string) string {
	if filepath.IsAbs(address) {
		return "unix"
	}
	return "tcp"
}

func forwardSessionGoneError(id string, err error) error {
	return fmt.Errorf("session %s closed before the forward could be opened: %w", id, err)
}
