package tailnet

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/rvabraham/spot/server/internal/server"
	"tailscale.com/client/local"
	"tailscale.com/ipn"
	"tailscale.com/ipn/ipnstate"
	"tailscale.com/tailcfg"
	"tailscale.com/tsnet"
	"tailscale.com/util/dnsname"
)

type Controller struct {
	root     string
	defaults server.ServerTailscaleEnableInput
	handler  http.Handler
	logger   *slog.Logger
	allowed  func() error

	ops      sync.Mutex
	mu       sync.RWMutex
	active   *node
	status   server.ServerTailscaleStatus
	listener func(server.ServerTailscaleStatus)
}

type node struct {
	cancel      context.CancelFunc
	ready, done chan struct{}
	client      *local.Client
	initErr     error
	dial        func(context.Context, string, string) (net.Conn, error)
}

func New(root string, defaults server.ServerTailscaleEnableInput, handler http.Handler, logger *slog.Logger, allowed func() error) *Controller {
	defaults.AuthKey = ""
	defaults.AdvertiseTags = nil
	return &Controller{root: root, defaults: defaults, handler: handler, logger: logger, allowed: allowed, status: disabledStatus("")}
}

func disabledStatus(message string) server.ServerTailscaleStatus {
	return server.ServerTailscaleStatus{State: "disabled", Error: message}
}

func (c *Controller) TailscaleStatus() server.ServerTailscaleStatus {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.status
}

func (c *Controller) SetTailscaleStatusListener(fn func(server.ServerTailscaleStatus)) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.listener = fn
}

func (c *Controller) publishLocked(status server.ServerTailscaleStatus) {
	prev := c.status
	c.status = status
	prevTags, tags := prev.Tags, status.Tags
	prev.Tags, status.Tags = nil, nil
	if c.listener != nil && (!sameStatus(prev, status) || !slices.Equal(prevTags, tags)) {
		c.listener(c.status)
	}
}

func sameStatus(a, b server.ServerTailscaleStatus) bool {
	return a.State == b.State && a.Error == b.Error && a.DNSName == b.DNSName && a.AuthURL == b.AuthURL && a.Account == b.Account && a.TailnetName == b.TailnetName && a.AllowTailnetMembers == b.AllowTailnetMembers && a.HTTPS == b.HTTPS && a.ControlURL == b.ControlURL && a.Outbound == b.Outbound
}

func (c *Controller) TailscaleEnable(_ context.Context, input server.ServerTailscaleEnableInput) (server.ServerTailscaleStatus, error) {
	c.ops.Lock()
	defer c.ops.Unlock()
	if c.allowed != nil {
		if err := c.allowed(); err != nil {
			return c.TailscaleStatus(), &server.TailscaleError{Code: "forbidden", Err: fmt.Errorf("Tailscale is turned off by the device policy: %w", err)}
		}
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.active != nil {
		status := c.status
		status.Outbound = input.Outbound
		c.publishLocked(status)
		return c.status, nil
	}
	config, err := resolveConfig(c.defaults, input)
	if err != nil {
		return c.status, &server.TailscaleError{Code: "bad_request", Err: err}
	}
	dir := stateDir(c.root, config.ControlURL)
	if err := os.MkdirAll(dir, 0700); err != nil {
		return c.status, fmt.Errorf("create Tailscale state directory: %w", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	n := &node{cancel: cancel, ready: make(chan struct{}), done: make(chan struct{})}
	c.active = n
	c.publishLocked(server.ServerTailscaleStatus{State: "starting", AllowTailnetMembers: config.AllowTailnetMembers, ControlURL: config.ControlURL, Outbound: config.Outbound})
	go c.run(ctx, n, dir, config)
	return c.status, nil
}

func (c *Controller) TailscaleDisable(context.Context) (server.ServerTailscaleStatus, error) {
	c.ops.Lock()
	defer c.ops.Unlock()
	c.disable()
	return c.TailscaleStatus(), nil
}

func (c *Controller) disable() {
	c.mu.RLock()
	n := c.active
	c.mu.RUnlock()
	if n != nil {
		n.cancel()
		<-n.done
	}
}

func (c *Controller) TailscaleLogin(ctx context.Context) (server.ServerTailscaleStatus, error) {
	return c.mutate(ctx, "enable Tailscale before requesting a sign-in link", func(n *node) error {
		if status := c.TailscaleStatus(); status.AuthURL != "" || status.State == "running" {
			return nil
		}
		return n.client.StartLoginInteractive(ctx)
	})
}

func (c *Controller) TailscaleRename(ctx context.Context, name string) (server.ServerTailscaleStatus, error) {
	return c.mutate(ctx, "enable Tailscale before renaming it, or pass the hostname when enabling it", func(n *node) error {
		if err := dnsname.ValidLabel(name); err != nil {
			return &server.TailscaleError{Code: "bad_request", Err: err}
		}
		_, err := n.client.EditPrefs(ctx, &ipn.MaskedPrefs{Prefs: ipn.Prefs{Hostname: name}, HostnameSet: true})
		return err
	})
}

func (c *Controller) TailscaleLogout(ctx context.Context) (server.ServerTailscaleStatus, error) {
	return c.mutate(ctx, "", func(n *node) error {
		if err := n.client.Logout(ctx); err != nil {
			return err
		}
		c.disable()
		return nil
	})
}

func (c *Controller) mutate(ctx context.Context, offError string, change func(*node) error) (server.ServerTailscaleStatus, error) {
	c.ops.Lock()
	defer c.ops.Unlock()
	c.mu.RLock()
	n := c.active
	c.mu.RUnlock()
	if n == nil {
		if offError == "" {
			return c.TailscaleStatus(), nil
		}
		return c.TailscaleStatus(), &server.TailscaleError{Code: "conflict", Err: errors.New(offError)}
	}
	select {
	case <-ctx.Done():
		return c.TailscaleStatus(), ctx.Err()
	case <-n.ready:
		if n.initErr != nil {
			return c.TailscaleStatus(), n.initErr
		}
	}
	err := change(n)
	return c.TailscaleStatus(), err
}

func (c *Controller) run(ctx context.Context, n *node, dir string, config server.ServerTailscaleEnableInput) {
	var reason string
	defer func() {
		n.cancel()
		c.mu.Lock()
		c.active = nil
		c.publishLocked(disabledStatus(reason))
		c.mu.Unlock()
		close(n.done)
	}()
	ts := &tsnet.Server{Dir: dir, Hostname: config.Hostname, ControlURL: config.ControlURL, AuthKey: config.AuthKey, AdvertiseTags: config.AdvertiseTags, UserLogf: func(string, ...any) {}}
	n.client, n.initErr = ts.LocalClient()
	n.dial = ts.Dial
	close(n.ready)
	if n.initErr != nil {
		reason = "Tailscale failed to start"
		c.logger.Warn(reason)
		return
	}
	defer ts.Close()
	var serving *http.Server
	defer func() {
		if serving != nil {
			_ = serving.Close()
		}
	}()
	tick := time.NewTicker(350 * time.Millisecond)
	defer tick.Stop()
	for ctx.Err() == nil {
		if c.allowed != nil {
			if err := c.allowed(); err != nil {
				reason = err.Error()
				return
			}
		}
		st, err := n.client.StatusWithoutPeers(ctx)
		if err == nil {
			status := projectStatus(st, config)
			if status.State == "running" {
				if len(st.CertDomains) == 0 && config.ControlURL != "" {
					reason = fmt.Sprintf("The control server at %s doesn't issue HTTPS certificates, which Spot needs to serve over the tailnet. On Headscale, turn on dns.certificates with a dns.challenge.provider, then turn Tailscale on again.", config.ControlURL)
					return
				}
				if st.CurrentTailnet != nil && st.CurrentTailnet.MagicDNSEnabled && slices.Contains(st.CertDomains, status.DNSName) {
					if serving == nil {
						serving, err = c.serve(ctx, ts, n.client, config.AllowTailnetMembers)
						if err != nil {
							reason = "Tailscale HTTPS failed to listen"
							return
						}
					}
					status.HTTPS = server.ServerTailscaleHTTPSStatus{State: "available", URL: "https://" + status.DNSName}
				}
			}
			if status.HTTPS.State != "available" && serving != nil {
				_ = serving.Close()
				serving = nil
			}
			c.mu.Lock()
			status.Outbound = c.status.Outbound
			c.publishLocked(status)
			c.mu.Unlock()
		}
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
	}
}

func (c *Controller) DialOutbound(ctx context.Context, address string) (net.Conn, error) {
	c.mu.RLock()
	n, status := c.active, c.status
	c.mu.RUnlock()
	if n == nil || status.State != "running" || !status.Outbound {
		return nil, &server.TailscaleError{Code: "conflict", Err: errors.New("Tailscale outbound is not running")}
	}
	if c.allowed != nil {
		if err := c.allowed(); err != nil {
			return nil, &server.TailscaleError{Code: "forbidden", Err: err}
		}
	}
	return n.dial(ctx, "tcp", address)
}

func projectStatus(st *ipnstate.Status, config server.ServerTailscaleEnableInput) server.ServerTailscaleStatus {
	status := server.ServerTailscaleStatus{State: "starting", AllowTailnetMembers: config.AllowTailnetMembers, ControlURL: config.ControlURL, HTTPS: server.ServerTailscaleHTTPSStatus{State: "pending"}}
	switch st.BackendState {
	case ipn.NeedsLogin.String():
		status.State, status.AuthURL = "needs_login", st.AuthURL
	case ipn.NeedsMachineAuth.String():
		status.State = "needs_machine_approval"
	case ipn.Running.String():
		status.State = "running"
	}
	if st.Self != nil {
		status.DNSName = strings.TrimSuffix(st.Self.DNSName, ".")
		if st.Self.Tags != nil {
			status.Tags = st.Self.Tags.AsSlice()
		}
		if profile, ok := st.User[st.Self.UserID]; ok && len(status.Tags) == 0 {
			status.Account.LoginName = profile.LoginName
		}
	}
	if st.CurrentTailnet != nil {
		status.TailnetName = st.CurrentTailnet.Name
	}
	return status
}

func admitPeer(self, peer tailcfg.UserID, tagged, allowMembers bool) bool {
	return allowMembers || (self != 0 && self == peer && !tagged)
}
