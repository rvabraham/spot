package http

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/rvabraham/spot/server/internal/server"
	"tailscale.com/net/tsaddr"
	"tailscale.com/util/dnsname"
)

const TailnetDialProtocol = "rex.bytes.v1"

func IsTailnetHost(host string) bool {
	if addr, err := netip.ParseAddr(host); err == nil {
		return addr.Zone() == "" && tsaddr.IsTailscaleIP(addr.Unmap())
	}
	host = strings.TrimSuffix(strings.ToLower(host), ".")
	return strings.HasSuffix(host, ".ts.net") && dnsname.ValidHostname(host) == nil
}

func (s *SessionControl) TailnetDial(w http.ResponseWriter, r *http.Request) {
	p := principalFor(r.Context())
	if p.Transport != "unix" || p.UID == nil || *p.UID != os.Geteuid() || len(r.Header.Values("Origin")) != 0 {
		http.Error(w, "tailnet dialing requires a local client running as the server user", http.StatusForbidden)
		return
	}
	host, port := r.URL.Query().Get("host"), r.URL.Query().Get("port")
	num, err := strconv.ParseUint(port, 10, 16)
	upgrade := slicesContainFold(strings.Split(r.Header.Get("Connection"), ","), "upgrade")
	if r.Method != http.MethodGet || !upgrade || !strings.EqualFold(r.Header.Get("Upgrade"), TailnetDialProtocol) || err != nil || num == 0 || !IsTailnetHost(host) {
		http.Error(w, "a tailnet host, TCP port and upgrade are required", http.StatusBadRequest)
		return
	}
	port = strconv.FormatUint(num, 10)
	if !s.hosts.allowsTailnetDial(host, port) {
		http.Error(w, "the address is not in the server's host list", http.StatusForbidden)
		return
	}
	s.mu.RLock()
	controller, ok := s.tailscale.(interface {
		DialOutbound(context.Context, string) (net.Conn, error)
	})
	s.mu.RUnlock()
	if !ok {
		http.Error(w, "Tailscale is unavailable", http.StatusBadRequest)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()
	conn, err := controller.DialOutbound(ctx, net.JoinHostPort(host, port))
	if err != nil {
		var status *server.TailscaleError
		code := http.StatusBadGateway
		if errors.As(err, &status) {
			switch status.Code {
			case "conflict":
				code = http.StatusConflict
			case "forbidden":
				code = http.StatusForbidden
			}
		}
		http.Error(w, err.Error(), code)
		return
	}
	defer conn.Close()
	if r.URL.Query().Get("tls") == "1" {
		secure := tls.Client(conn, &tls.Config{ServerName: host, MinVersion: tls.VersionTLS12})
		if err := secure.HandshakeContext(ctx); err != nil {
			http.Error(w, err.Error(), http.StatusBadGateway)
			return
		}
		conn = secure
	}
	local, buf, err := http.NewResponseController(w).Hijack()
	if err != nil {
		return
	}
	defer local.Close()
	stop := context.AfterFunc(r.Context(), func() {
		_ = local.Close()
		_ = conn.Close()
	})
	defer stop()
	_, err = fmt.Fprintf(buf, "HTTP/1.1 101 Switching Protocols\r\nConnection: Upgrade\r\nUpgrade: %s\r\n\r\n", TailnetDialProtocol)
	if err != nil || buf.Flush() != nil {
		return
	}
	done := make(chan struct{}, 1)
	go func() {
		_, _ = io.Copy(conn, buf)
		if tcp, ok := conn.(interface{ CloseWrite() error }); ok {
			_ = tcp.CloseWrite()
		} else {
			_ = conn.Close()
		}
		done <- struct{}{}
	}()
	_, _ = io.Copy(local, conn)
	_ = local.Close()
	_ = conn.Close()
	<-done
}

func slicesContainFold(values []string, want string) bool {
	for _, value := range values {
		if strings.EqualFold(strings.TrimSpace(value), want) {
			return true
		}
	}
	return false
}

func (h *fixtureHosts) allowsTailnetDial(host, port string) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	host = strings.TrimSuffix(host, ".")
	for _, item := range h.items {
		var endpoints []string
		_ = json.Unmarshal(item["endpoints"], &endpoints)
		for _, endpoint := range endpoints {
			if !strings.Contains(endpoint, "://") {
				if strings.EqualFold(strings.TrimSuffix(endpoint, "."), host) {
					return true
				}
				endpoint = "https://" + endpoint
			}
			u, err := url.Parse(endpoint)
			if err == nil && u.Hostname() != "" && u.User == nil && strings.EqualFold(strings.TrimSuffix(u.Hostname(), "."), host) && (u.Port() == "" || u.Port() == port) {
				return true
			}
		}
	}
	return false
}
