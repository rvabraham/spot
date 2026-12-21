package http

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/user"
	"runtime"
	"runtime/debug"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/rvabraham/spot/server/blocks/terminal"
	"github.com/rvabraham/spot/server/internal/buildversion"
	"github.com/rvabraham/spot/server/internal/localendpoint"
	"github.com/rvabraham/spot/server/internal/loginbroker"
	"github.com/rvabraham/spot/server/internal/session"
	"github.com/rvabraham/spot/server/internal/sessionapi"
	"github.com/rvabraham/spot/server/sdk/apitypes"
)

type fixtureState struct {
	started   time.Time
	instance  string
	host      string
	listeners []fixtureListener
	mu        sync.Mutex
	clients   []*fixtureClient
	pending   map[string]*pendingPerform
}

type fixturePrincipal struct {
	Kind      string   `json:"kind"`
	Transport string   `json:"transport"`
	Display   string   `json:"display"`
	UID       *int     `json:"uid,omitempty"`
	GID       *int     `json:"gid,omitempty"`
	PID       *int     `json:"pid,omitempty"`
	SID       string   `json:"sid,omitempty"`
	UserID    string   `json:"user_id,omitempty"`
	LoginName string   `json:"login_name,omitempty"`
	Node      string   `json:"node,omitempty"`
	Tags      []string `json:"tags,omitempty"`
	Remote    string   `json:"remote_addr,omitempty"`
	Path      []string `json:"path,omitempty"`
}

var localPrincipal = fixturePrincipal{Kind: "anonymous", Transport: "tcp", Display: "anonymous"}

type fixturePrincipalKey struct{}

// SetPeerPrincipal reports the Unix identity supplied by the listening socket.
func SetPeerPrincipal(ctx context.Context, conn net.Conn) context.Context {
	if uid, gid, pid, ok := unixPeer(conn); ok {
		var address string
		if runtime.GOOS == "linux" {
			address = conn.RemoteAddr().String()
			if address == "" {
				address = "@"
			}
		}
		return context.WithValue(ctx, fixturePrincipalKey{}, fixturePrincipal{
			Kind: "peer", Transport: "unix", Display: fmt.Sprintf("uid %d", uid),
			Remote: address, UID: &uid, GID: &gid, PID: &pid,
		})
	}
	if sid, pid, ok := localendpoint.PipePeer(conn); ok {
		p := fixturePrincipal{Kind: "windows_peer", Transport: "named_pipe", Display: sid, SID: sid, Remote: conn.RemoteAddr().String()}
		if pid != 0 {
			p.PID = &pid
		}
		return context.WithValue(ctx, fixturePrincipalKey{}, p)
	}
	return ctx
}

func principalFor(ctx context.Context) fixturePrincipal {
	if p, ok := ctx.Value(fixturePrincipalKey{}).(fixturePrincipal); ok {
		return p
	}
	return localPrincipal
}

func WithBrokerPrincipal(r *http.Request) *http.Request {
	if loginbroker.SessionAccount(r.Context()) == "" {
		return r
	}
	p := principalFor(r.Context())
	if p.UID != nil && *p.UID == 0 && p.Transport == "unix" {
		var id loginbroker.TailnetIdentity
		if raw := r.Header.Get(loginbroker.TailnetIdentityHeader); raw != "" && json.Unmarshal([]byte(raw), &id) == nil {
			display := id.LoginName
			if len(id.Tags) > 0 {
				display = id.Tags[0]
			}
			p := fixturePrincipal{Kind: "tailscale", Transport: "tailscale", Display: display,
				LoginName: id.LoginName, Node: id.Node, Tags: id.Tags,
				Remote: id.Remote, Path: []string{id.Listener}}
			if id.UserID != 0 {
				p.UserID = fmt.Sprintf("userid:%d", id.UserID)
			}
			return r.WithContext(context.WithValue(r.Context(), fixturePrincipalKey{}, p))
		}
		if remote := r.Header.Get(loginbroker.AnonymousRemoteHeader); remote != "" {
			p := localPrincipal
			p.Remote = remote
			return r.WithContext(context.WithValue(r.Context(), fixturePrincipalKey{}, p))
		}
	}
	return r
}

type fixtureListener struct {
	Endpoint  string   `json:"endpoint"`
	Addresses []string `json:"addresses"`
	Transport string   `json:"transport"`
	Admission string   `json:"admission"`
	Primary   bool     `json:"primary"`
}

func (s *SessionControl) SetLocalStatus(endpoint localendpoint.Endpoint, host string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.fixture.host = host
	transport := endpoint.Network
	if transport == "npipe" {
		transport = "named_pipe"
	}
	s.fixture.listeners = []fixtureListener{{endpoint.String(), []string{endpoint.Address}, transport, "peer_credentials", true}}
}

func (s *SessionControl) AddListenerStatus(endpoint string, address net.Addr, anonymous bool) {
	transport, admission := "tcp", "authenticated"
	if address.Network() == "unix" {
		transport, admission = "unix", "peer_credentials"
	} else if anonymous {
		admission = "anonymous"
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.fixture.listeners = append(s.fixture.listeners, fixtureListener{endpoint, []string{address.String()}, transport, admission, false})
}

type fixtureClient struct {
	ID        string           `json:"client_id"`
	Principal fixturePrincipal `json:"principal"`
	Connected time.Time        `json:"connected_at"`
	Info      *struct {
		Label string `json:"label"`
	} `json:"info,omitempty"`
	Sessions []string `json:"session_ids,omitempty"`
	actions  []declaredAction
	perform  *clientPerformQueue
	attached map[apitypes.SessionID]time.Time
}

func (f *fixtureState) addClient(ctx context.Context, scope *connectionScope) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.clients = append(f.clients, &fixtureClient{ID: scope.id, Principal: principalFor(ctx), Connected: time.Now().UTC(), attached: make(map[apitypes.SessionID]time.Time), perform: &clientPerformQueue{ctx: ctx, events: scope.perform}})
}

func (f *fixtureState) removeClient(id string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.clients = slices.DeleteFunc(f.clients, func(c *fixtureClient) bool { return c.ID == id })
}

func (f *fixtureState) setAttachment(client string, id apitypes.SessionID, attached bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, c := range f.clients {
		if c.ID != client {
			continue
		}
		if attached {
			c.attached[id] = time.Now().UTC()
		} else {
			delete(c.attached, id)
		}
		return
	}
}

func (f *fixtureState) removeSession(id apitypes.SessionID) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, c := range f.clients {
		delete(c.attached, id)
	}
}

func (f *fixtureState) clientsFor(id apitypes.SessionID, sessionView bool) []fixtureClient {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := make([]fixtureClient, 0, len(f.clients))
	for _, c := range f.clients {
		item := *c
		if !id.IsZero() {
			when, ok := c.attached[id]
			if !ok {
				continue
			}
			if sessionView {
				item.Connected = when
			}
		}
		if !sessionView {
			for id := range c.attached {
				item.Sessions = append(item.Sessions, id.String())
			}
			slices.Sort(item.Sessions)
		}
		item.attached = nil
		out = append(out, item)
	}
	if sessionView {
		slices.SortStableFunc(out, func(a, b fixtureClient) int { return a.Connected.Compare(b.Connected) })
	}
	return out
}

type fixtureClients struct {
	Clients []fixtureClient `json:"clients"`
}

func (s *SessionControl) addFixtureMethods(methods map[string]Method) {
	methods["server.status"] = decodeMethod(func(ctx context.Context, _ struct{}) (any, error) {
		status := s.fixtureStatus()
		if runtime.GOOS == "darwin" {
			if listeners, _ := status["listeners"].([]fixtureListener); len(listeners) != 0 {
				status["endpoint"] = listeners[0].Endpoint
			}
			if path := os.Getenv("SPOT_SERVER_LOG_PATH"); path != "" {
				status["log_path"] = path
			}
			status["you"] = principalFor(ctx)
			if s.apiRevision == PreviewRevision {
				status["terminal_snapshots"] = terminal.SnapshotsAvailable
			}
		}
		return status, nil
	})
	methods["server.tailscale.disable"] = decodeMethod(func(_ context.Context, _ struct{}) (any, error) {
		// ? This fixture never starts a Tailscale node; disable is idempotent.
		return map[string]any{"tailscale": disabledTailscale()}, nil
	})
	if s.apiRevision == PreviewRevision {
		methods["server.tailscale.enable"] = decodeMethod(func(_ context.Context, in struct {
			Hostname            string   `json:"hostname"`
			AllowTailnetMembers bool     `json:"allow_tailnet_members"`
			AuthKey             string   `json:"auth_key"`
			AdvertiseTags       []string `json:"advertise_tags"`
			ControlURL          string   `json:"control_url"`
			Outbound            bool     `json:"outbound"`
		}) (any, error) {
			if in.ControlURL != "" {
				u, err := url.Parse(in.ControlURL)
				if err != nil {
					return nil, previewError("bad_request", "constructing tailscale node: invalid tailscale control URL %q: %v", in.ControlURL, err)
				}
				if u.Scheme != "http" && u.Scheme != "https" {
					return nil, previewError("bad_request", "constructing tailscale node: invalid tailscale control URL %q: scheme must be http or https", in.ControlURL)
				}
				if u.Hostname() == "" {
					return nil, previewError("bad_request", "constructing tailscale node: invalid tailscale control URL %q: missing host", in.ControlURL)
				}
			}
			return nil, previewError("not_supported", "embedded Tailscale is unavailable in this Spot build")
		})
		methods["server.tailscale.login"] = decodeMethod(func(_ context.Context, _ struct{}) (any, error) {
			return nil, previewError("conflict", "enable Tailscale before requesting a sign-in link")
		})
		methods["server.tailscale.logout"] = methods["server.tailscale.disable"]
		methods["server.tailscale.rename"] = decodeMethod(func(_ context.Context, _ struct {
			Hostname string `json:"hostname"`
		}) (any, error) {
			return nil, previewError("conflict", "enable Tailscale before renaming it, or pass the hostname when enabling it")
		})
	}
	methods["server.version"] = decodeMethod(func(_ context.Context, _ struct{}) (any, error) {
		fallback := "fixture"
		version := map[string]any{"platform": runtime.GOOS + "_" + runtime.GOARCH, "dirty": false, "api_revision": s.apiRevision}
		if build, ok := debug.ReadBuildInfo(); ok {
			if build.Main.Version != "" && build.Main.Version != "(devel)" {
				fallback = build.Main.Version
			}
			for _, field := range build.Settings {
				switch field.Key {
				case "vcs.revision":
					version["commit"] = field.Value
				case "vcs.time":
					version["built_at"] = field.Value
				case "vcs.modified":
					version["dirty"] = field.Value == "true"
				}
			}
		}
		version["rex_version"] = buildversion.Or(fallback)
		return version, nil
	})
	methods["server.whoami"] = decodeMethod(func(ctx context.Context, _ struct{}) (any, error) {
		p := principalFor(ctx)
		out := map[string]any{"principal": p}
		if account := loginbroker.SessionAccount(ctx); account != "" {
			p.Path = append(p.Path, "login-server")
			out["principal"] = p
			out["account"] = account
		} else if p.UID != nil {
			if account, err := user.LookupId(strconv.Itoa(*p.UID)); err == nil {
				out["account"] = account.Username
			}
		}
		if p.SID != "" {
			if account, err := user.LookupId(p.SID); err == nil {
				out["account"] = account.Username
			}
		}
		return out, nil
	})
	methods["client.list"] = decodeMethod(func(_ context.Context, args struct {
		sessionTarget
		Kinds []string `json:"kinds"`
	}) (any, error) {
		if !args.SessionID.IsZero() {
			if _, err := s.lookup(args.SessionID); err != nil {
				return nil, err
			}
		}
		if len(args.Kinds) > 0 {
			return fixtureClients{[]fixtureClient{}}, nil
		}
		return fixtureClients{s.fixture.clientsFor(args.SessionID, false)}, nil
	})
	methods["session.list_clients"] = inSession(s, func(_ context.Context, sess *session.Session, args sessionTarget) (any, error) {
		clients := s.fixture.clientsFor(args.SessionID, true)
		byID := make(map[string]fixtureClient, len(clients))
		for _, client := range clients {
			byID[client.ID] = client
		}
		out := sessionapi.ListClients(sess, func(info session.ClientInfo) (fixtureClient, bool) {
			client, ok := byID[info.ID]
			return client, ok
		})
		slices.SortStableFunc(out, func(a, b fixtureClient) int { return a.Connected.Compare(b.Connected) })
		return fixtureClients{out}, nil
	})
	methods["client.inspect"] = decodeMethod(func(_ context.Context, args struct {
		ID string `json:"client_id"`
	}) (any, error) {
		for _, c := range s.fixture.clientsFor(apitypes.SessionID{}, false) {
			if c.ID == args.ID {
				return struct {
					Client  fixtureClient    `json:"client"`
					Actions []declaredAction `json:"actions,omitempty"`
				}{c, c.actions}, nil
			}
		}
		return nil, errors.New("client not found")
	})
	methods["client.set_label"] = decodeMethod(func(ctx context.Context, args struct {
		Label *string `json:"label"`
	}) (any, error) {
		if args.Label == nil || len(strings.TrimSpace(*args.Label)) > 64 {
			return nil, errors.New("bad_request: invalid client label")
		}
		for _, r := range *args.Label {
			if unicode.IsControl(r) {
				return nil, errors.New("bad_request: invalid client label")
			}
		}
		scope, _ := ctx.Value(connectionKey{}).(*connectionScope)
		if scope == nil {
			return nil, errors.New("control connection required")
		}
		client, err := s.fixture.setLabel(scope.id, strings.TrimSpace(*args.Label))
		if err == nil {
			_, _ = s.events.Publish("client_changed", map[string]any{"client": client})
		}
		return struct{}{}, err
	})
}

func (f *fixtureState) setLabel(id, label string) (fixtureClient, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, c := range f.clients {
		if c.ID != id {
			continue
		}
		c.Info = nil
		if label != "" {
			c.Info = &struct {
				Label string `json:"label"`
			}{label}
		}
		return *c, nil
	}
	return fixtureClient{}, errors.New("client not found")
}

func (s *SessionControl) fixtureStatus() map[string]any {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return map[string]any{"pid": os.Getpid(), "instance_id": s.fixture.instance, "host_id": s.fixture.host,
		"started_at": s.fixture.started, "exit_empty": s.exitEmpty, "session_count": len(s.sessions), "api_revision": s.apiRevision,
		"rex_version": buildversion.Or("fixture"),
		"config":      s.config.status(s.apiRevision == PreviewRevision), "listeners": s.fixture.listeners, "pairing": map[string]string{"state": "off"},
		"tailscale": disabledTailscale()}
}

func disabledTailscale() map[string]any {
	return map[string]any{"state": "disabled", "allow_tailnet_members": false}
}
