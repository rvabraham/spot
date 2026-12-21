package cli

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/rvabraham/spot/server/internal/devicepair"
	"github.com/rvabraham/spot/server/internal/devicepolicy"
	control "github.com/rvabraham/spot/server/internal/server/http"
	"github.com/spf13/cobra"
)

type endpoint struct {
	server           string
	client           string
	timeout          time.Duration
	autostartEnabled bool
	autostartWarning string
	color            ColorMode
	env              colorEnvironment
}

func (t *endpoint) url(path string) (*url.URL, error) {
	endpoint, err := url.Parse(t.server)
	if err != nil || endpoint.Host == "" {
		return nil, errors.New("explicit HTTP or WebSocket server URL required")
	}
	switch endpoint.Scheme {
	case "http", "https", "ws", "wss":
	default:
		return nil, errors.New("explicit HTTP or WebSocket server URL required")
	}
	if endpoint.Path == "" || endpoint.Path == "/" || path != "/api/control" {
		endpoint.Path = path
	}
	return endpoint, nil
}

func (t *endpoint) callAPIMethod(cmd *cobra.Command, session, method string, payload json.RawMessage) (json.RawMessage, error) {
	invoker := requestInvoker{endpoint: t, session: session}
	return invoker.InvokeRaw(cmd.Context(), method, payload)
}

func (t *endpoint) invokeAPI(ctx context.Context, session, method string, payload json.RawMessage) (json.RawMessage, error) {
	target := *t
	target.server = t.serverEndpoint()
	t = &target
	if t.isHostLabel() || strings.HasPrefix(t.server, "pair://") {
		client, err := t.openHostControl(ctx)
		if err != nil {
			return nil, err
		}
		defer client.Close()
		return client.CallAttached(ctx, session, method, payload)
	}
	if socket, ok := strings.CutPrefix(t.server, "unix://"); ok {
		if !filepath.IsAbs(socket) {
			return nil, errors.New("an absolute Unix socket path is required")
		}
		return control.CallUnixAttached(ctx, socket, session, method, payload)
	}
	endpoint, err := t.url("/api/control")
	if err != nil {
		return nil, err
	}
	client, err := t.openRemoteControl(ctx, endpoint)
	if err != nil {
		return nil, err
	}
	defer client.Close()
	return client.CallAttached(ctx, session, method, payload)
}

// ? The fixture does not set native identity headers.
func (t *endpoint) controlOptions() http.Header { return nil }

func (t *endpoint) connect(ctx context.Context) (*control.ControlClient, error) {
	client, err := t.openControl(ctx)
	if err != nil {
		return nil, t.connectTimeoutError(ctx, err)
	}
	return client, nil
}

func (t *endpoint) openControl(ctx context.Context) (*control.ControlClient, error) {
	target := *t
	target.server = t.serverEndpoint()
	t = &target
	if t.isHostLabel() || strings.HasPrefix(t.server, "pair://") {
		return t.openHostControl(ctx)
	}
	if socket, ok := strings.CutPrefix(t.server, "unix://"); ok {
		if !filepath.IsAbs(socket) {
			return nil, errors.New("an absolute Unix socket path is required")
		}
		return control.OpenUnixControl(ctx, socket)
	}
	address, err := t.url("/api/control")
	if err != nil {
		return nil, err
	}
	return t.openRemoteControl(ctx, address)
}

func (t *endpoint) isHostLabel() bool {
	return t.server != "" && !strings.ContainsAny(t.server, ":/\\")
}

func (t *endpoint) openHostControl(ctx context.Context) (*control.ControlClient, error) {
	if t.isHostLabel() {
		root, err := serverStateRoot("")
		if err != nil {
			return nil, err
		}
		addresses, err := devicepair.HostEndpoints(root, t.server)
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			return nil, err
		}
		if len(addresses) > 0 {
			var last error
			for _, address := range addresses {
				target := *t
				target.server = hostControlEndpoint(address)
				if target.isHostLabel() {
					continue
				}
				var client *control.ControlClient
				if strings.HasPrefix(address, "pair://") {
					client, last = t.openPairedControl(ctx)
				} else {
					client, last = target.openControl(ctx)
				}
				if last == nil {
					return client, nil
				}
			}
			if last != nil {
				return nil, last
			}
		}
	}
	return t.openPairedControl(ctx)
}

func (t *endpoint) openPairedControl(ctx context.Context) (*control.ControlClient, error) {
	if err := devicepolicy.Current().AllowPairing(); err != nil {
		return nil, err
	}
	root, err := serverStateRoot("")
	if err != nil {
		return nil, err
	}
	var peer devicepair.Peer
	if strings.HasPrefix(t.server, "pair://") {
		peer, err = devicepair.LookupEndpoint(root, t.server)
	} else {
		peer, err = devicepair.Lookup(root, t.server)
	}
	if errors.Is(err, os.ErrNotExist) {
		return nil, errors.New("explicit HTTP or WebSocket server URL required")
	}
	if err != nil {
		return nil, err
	}
	transport, closeTransport := peer.HTTPClient()
	return control.OpenTransportControl(ctx, "ws://rex/api/control", transport, closeTransport)
}

func (t *endpoint) newAPICommand() *cobra.Command {
	cmd := &cobra.Command{Use: "api", RunE: func(cmd *cobra.Command, _ []string) error { return cmd.Help() }}
	cmd.AddCommand(t.newAPICallCommand(), t.newAPIListCommand(), t.newAPIDescribeCommand())
	return cmd
}

func (t *endpoint) newAPICallCommand() *cobra.Command {
	var scope scopeOptions
	cmd := &cobra.Command{Use: "call METHOD [ARGS]", Args: validateAPICallArgs, RunE: func(cmd *cobra.Command, args []string) error {
		if err := scope.validate(); err != nil {
			return err
		}
		payload, err := readCallArgs(cmd, args[1:])
		if err != nil {
			return err
		}
		selected := scope.session
		if selected == "" {
			var err error
			selected, err = sessionIDFromAPIArgs(payload)
			if err != nil {
				return err
			}
		} else {
			var err error
			payload, err = addSessionIDToAPIArgs(payload, selected)
			if err != nil {
				return err
			}
		}
		data, err := t.callAPIMethod(cmd, selected, args[0], payload)
		if err != nil {
			return requestTooLarge(err, "")
		}
		return renderAPIJSON(cmd.OutOrStdout(), data, false)
	}}
	scopeFlags(cmd, &scope)
	return cmd
}

func validateAPICallArgs(cmd *cobra.Command, args []string) error {
	if err := cobra.RangeArgs(1, 2)(cmd, args); err != nil {
		return err
	}
	return validateAPIMethodName(args[0])
}

func readCallArgs(cmd *cobra.Command, args []string) (json.RawMessage, error) {
	if len(args) == 0 {
		return nil, nil
	}
	var input io.Reader
	switch arg := args[0]; {
	case arg == "-":
		input = cmd.InOrStdin()
	case strings.HasPrefix(arg, "@"):
		f, err := os.Open(arg[1:])
		if err != nil {
			return nil, err
		}
		defer f.Close()
		input = f
	default:
		input = strings.NewReader(arg)
	}
	payload, err := io.ReadAll(io.LimitReader(input, 1<<20+1))
	if err != nil {
		return nil, err
	}
	if len(payload) == 0 || len(payload) > 1<<20 {
		return nil, errors.New("invalid argument size")
	}
	return payload, nil
}

func validateAPIMethodName(name string) error {
	if name == "" || strings.ContainsAny(name, " \r\n\t") {
		return errors.New("method name must not be empty or contain whitespace")
	}
	return nil
}
func apiArgs(payload json.RawMessage) (map[string]json.RawMessage, error) {
	values := make(map[string]json.RawMessage)
	if len(payload) != 0 {
		if err := json.Unmarshal(payload, &values); err != nil || values == nil {
			return nil, errors.New("ARGS must be a JSON object")
		}
	}
	return values, nil
}
func sessionIDFromAPIArgs(payload json.RawMessage) (string, error) {
	values, err := apiArgs(payload)
	if err != nil {
		return "", err
	}
	var id string
	if value, ok := values["session_id"]; ok {
		if err := json.Unmarshal(value, &id); err != nil || id == "" {
			return "", errors.New("session_id must be a nonempty string")
		}
	}
	return id, nil
}
func addSessionIDToAPIArgs(payload json.RawMessage, id string) (json.RawMessage, error) {
	prior, err := sessionIDFromAPIArgs(payload)
	if err != nil {
		return nil, err
	}
	if prior == id {
		return payload, nil
	}
	if prior != "" {
		return nil, errors.New("session_id does not match --session")
	}
	value, _ := json.Marshal(id)
	return withLeadingMember(payload, "session_id", value)
}
