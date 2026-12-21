package loginbroker

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"mime"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"time"

	"github.com/rvabraham/spot/server/internal/localendpoint"
	"golang.org/x/sys/unix"
)

const defaultTailscaledSocket = "/var/run/tailscale/tailscaled.sock"

func listenTailnet(ctx context.Context, address string) (net.Listener, error) {
	host, _, err := net.SplitHostPort(address)
	if err != nil {
		return nil, err
	}
	ifaces, err := net.Interfaces()
	if err != nil {
		return nil, err
	}
	for _, iface := range ifaces {
		addresses, err := iface.Addrs()
		if err != nil {
			return nil, err
		}
		for _, addr := range addresses {
			ip, _, _ := strings.Cut(addr.String(), "/")
			if ip != host {
				continue
			}
			cfg := net.ListenConfig{Control: func(_, _ string, c syscall.RawConn) error {
				var bindErr error
				if err := c.Control(func(fd uintptr) { bindErr = unix.BindToDevice(int(fd), iface.Name) }); err != nil {
					return err
				}
				return bindErr
			}}
			return cfg.Listen(ctx, "tcp", address)
		}
	}
	return nil, fmt.Errorf("no local interface has tailnet address %s; use tailnet-serve with userspace tailscaled", host)
}

func listenServeSocket(path string, uid uint32) (net.Listener, error) {
	if path == "" || !filepath.IsAbs(path) || filepath.Clean(path) != path {
		return nil, errors.New("tailnet-serve requires a clean absolute Unix socket")
	}
	if err := trustedPath(filepath.Dir(path)); err != nil {
		return nil, err
	}
	ln, err := (localendpoint.Endpoint{Network: "unix", Address: path}).Listen(0600)
	if err != nil {
		return nil, err
	}
	if err := os.Chown(path, int(uid), -1); err != nil {
		_ = ln.Close()
		return nil, err
	}
	return ln, nil
}

type tailnet struct {
	client *http.Client
	uid    uint32
}

type tailnetStatus struct {
	TailscaleIPs []netip.Addr
	Self         struct{ ID string }
}

func openTailnet(ctx context.Context, path string) (*tailnet, tailnetStatus, error) {
	if path == "" {
		path = defaultTailscaledSocket
	}
	var status tailnetStatus
	fi, err := os.Stat(path)
	if err != nil {
		return nil, status, fmt.Errorf("connecting to tailscaled at %s: %w", path, err)
	}
	if fi.Mode()&os.ModeSocket == 0 {
		return nil, status, fmt.Errorf("tailscaled path is not a socket: %s", path)
	}
	t := &tailnet{uid: fi.Sys().(*syscall.Stat_t).Uid}
	t.client = &http.Client{Timeout: 5 * time.Second, Transport: &http.Transport{
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			c, err := (&net.Dialer{}).DialContext(ctx, "unix", path)
			if err != nil {
				return nil, err
			}
			if uid, err := peerUID(c); err != nil || uid != t.uid {
				_ = c.Close()
				return nil, errors.New("tailscaled LocalAPI peer UID did not match its socket owner")
			}
			return c, nil
		},
	}, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	if err := t.get(ctx, "status?peers=false", &status); err != nil {
		return nil, status, fmt.Errorf("connecting to tailscaled at %s: %w", path, err)
	}
	return t, status, nil
}

func (t *tailnet) get(ctx context.Context, route string, out any) error {
	r, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://local-tailscaled.sock/localapi/v0/"+route, nil)
	if err != nil {
		return err
	}
	res, err := t.client.Do(r)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	switch res.StatusCode {
	case http.StatusNotFound:
		return errors.New("tailscaled peer not found")
	case http.StatusOK:
		return json.NewDecoder(res.Body).Decode(out)
	default:
		return fmt.Errorf("tailscaled LocalAPI: %s", res.Status)
	}
}

func (s tailnetStatus) bindAddresses(endpoint string) ([]string, error) {
	host, port, err := net.SplitHostPort(endpoint)
	if err != nil || port == "" {
		return nil, errors.New("tailnet endpoint requires a host:port (host may be empty)")
	}
	if host != "" {
		ip, err := netip.ParseAddr(host)
		if err != nil || !slices.Contains(s.TailscaleIPs, ip) {
			return nil, fmt.Errorf("%s is not one of this host's tailnet addresses", host)
		}
		return []string{net.JoinHostPort(host, port)}, nil
	}
	if len(s.TailscaleIPs) == 0 {
		return nil, errors.New("this host has no tailnet addresses")
	}
	addresses := make([]string, 0, len(s.TailscaleIPs))
	for _, ip := range s.TailscaleIPs {
		addresses = append(addresses, net.JoinHostPort(ip.String(), port))
	}
	return addresses, nil
}

func (t *tailnet) identify(r *http.Request, status tailnetStatus, mode string, uid int) (TailnetIdentity, error) {
	id := TailnetIdentity{Listener: mode, Remote: r.RemoteAddr}
	addr := r.RemoteAddr
	var login string
	if mode == "tailnet-serve" {
		if uid < 0 {
			return id, errors.New("Unix peer credentials were not recorded")
		}
		if uint32(uid) != t.uid {
			return id, fmt.Errorf("connection is not from tailscaled: it was opened by user %d, and tailscaled runs as user %d", uid, t.uid)
		}
		if len(r.Header.Values("Tailscale-Funnel-Request")) != 0 {
			return id, errors.New("Funnel requests are not accepted")
		}
		logins := r.Header.Values("Tailscale-User-Login")
		if len(logins) != 1 || logins[0] == "" {
			return id, errors.New("no Tailscale identity was forwarded; tagged devices have none, and this socket accepts only Tailscale Serve")
		}
		var err error
		login, err = new(mime.WordDecoder).DecodeHeader(logins[0])
		if err != nil {
			return id, errors.New("forwarded identity does not match tailscaled")
		}
		forwarded := r.Header.Values("X-Forwarded-For")
		if len(forwarded) != 1 {
			return id, errors.New("X-Forwarded-For must be exactly one IP address")
		}
		ip, err := netip.ParseAddr(strings.TrimSpace(forwarded[0]))
		if err != nil || ip.Zone() != "" {
			return id, errors.New("X-Forwarded-For must be exactly one IP address")
		}
		addr = ip.String()
		id.Remote = addr
	}
	ip, err := netip.ParseAddr(addr)
	if err != nil {
		from, err := netip.ParseAddrPort(addr)
		if err != nil {
			return id, err
		}
		ip = from.Addr()
	}
	if slices.Contains(status.TailscaleIPs, ip.Unmap()) {
		if mode == "tailnet-serve" {
			return id, errors.New("forwarded identity does not match tailscaled")
		}
		return id, errors.New("connection from this host's own tailnet address")
	}
	var peer struct {
		Node struct {
			ID       int64
			StableID string
			Name     string
			Tags     []string
			Hostinfo struct{ Hostname string }
		}
		UserProfile struct {
			ID        int64
			LoginName string
		}
	}
	if err := t.get(r.Context(), "whois?addr="+url.QueryEscape(addr), &peer); err != nil {
		return id, errors.New("connection was not classified by its listener")
	}
	if peer.Node.ID == 0 {
		return id, errors.New("tailscaled did not report the connecting node's ID")
	}
	if status.Self.ID != "" && status.Self.ID == peer.Node.StableID {
		return id, errors.New("connection from this host's own tailnet node")
	}
	if mode == "tailnet-serve" && (login != peer.UserProfile.LoginName || len(peer.Node.Tags) != 0) {
		return id, errors.New("forwarded identity does not match tailscaled")
	}
	id.LoginName, id.UserID, id.Node, id.Tags = peer.UserProfile.LoginName, peer.UserProfile.ID, peer.Node.Hostinfo.Hostname, peer.Node.Tags
	if id.Node == "" {
		id.Node, _, _ = strings.Cut(peer.Node.Name, ".")
	}
	if id.LoginName == "" && len(id.Tags) == 0 {
		return id, errors.New("tailscaled peer not found")
	}
	return id, nil
}
