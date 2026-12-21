package cli

import (
	"errors"
	"fmt"
	"net"
	"net/netip"
	"net/url"
	"strconv"
	"strings"
)

var forwardDefaultPorts = initForwardDefaultPorts()

func initForwardDefaultPorts() map[string]uint16 {
	return map[string]uint16{
		"http": 80, "https": 443, "ssh": 22,
		"postgres": 5432, "postgresql": 5432, "mysql": 3306,
		"redis": 6379, "vnc": 5900,
	}
}

type forwardTarget struct {
	url   *url.URL
	isURL bool
	host  string
	port  uint16
}

func parseForwardTarget(raw string) (forwardTarget, error) {
	if strings.Contains(raw, "://") {
		return parseForwardURL(raw)
	}
	host, port := "localhost", raw
	wantTarget := func() error {
		return fmt.Errorf("target %q: want a URL, host:port or port", raw)
	}
	hasColon := strings.Contains(raw, ":")
	if hasColon {
		var err error
		host, port, err = net.SplitHostPort(raw)
		if err != nil || host == "" {
			return forwardTarget{}, wantTarget()
		}
	}
	number, err := parseTargetPort(port)
	if err != nil {
		if !hasColon {
			return forwardTarget{}, wantTarget()
		}
		return forwardTarget{}, fmt.Errorf("target %q: %w", raw, err)
	}
	return forwardTarget{
		url:  &url.URL{Scheme: "http", Host: net.JoinHostPort(host, strconv.Itoa(int(number)))},
		host: host, port: number,
	}, nil
}

func parseForwardURL(raw string) (forwardTarget, error) {
	u, err := url.Parse(raw)
	if err != nil {
		return forwardTarget{}, fmt.Errorf("target %q: %w", raw, err)
	}
	if u.Scheme == "" {
		return forwardTarget{}, fmt.Errorf("target %q has no scheme", raw)
	}
	host := u.Hostname()
	if host == "" {
		host = "localhost"
	}
	port := forwardDefaultPorts[u.Scheme]
	if explicit := u.Port(); explicit != "" {
		port, err = parseTargetPort(explicit)
		if err != nil {
			return forwardTarget{}, fmt.Errorf("target %q: %w", raw, err)
		}
	} else if port == 0 {
		return forwardTarget{}, fmt.Errorf("target %q: give a port; spot does not know the usual port for %s", raw, u.Scheme)
	}
	return forwardTarget{url: u, isURL: true, host: host, port: port}, nil
}

func parseTargetPort(raw string) (uint16, error) {
	port, err := strconv.ParseUint(raw, 10, 16)
	if err != nil || port == 0 {
		return 0, fmt.Errorf("port %q is not a number from 1 to 65535", raw)
	}
	return uint16(port), nil
}

func (t forwardTarget) at(host string, port uint16) string {
	u := *t.url
	u.Host = net.JoinHostPort(host, strconv.Itoa(int(port)))
	return u.String()
}

func parseForwardBind(raw string) (netip.Addr, error) {
	switch raw {
	case "localhost":
		return netip.AddrFrom4([4]byte{127, 0, 0, 1}), nil
	case "", "*":
		return netip.IPv4Unspecified(), nil
	}
	addr, err := netip.ParseAddr(strings.TrimSuffix(strings.TrimPrefix(raw, "["), "]"))
	if err != nil {
		return netip.Addr{}, fmt.Errorf("--bind: bind address %q is not an IP address, localhost or *", raw)
	}
	if addr.Zone() != "" {
		return netip.Addr{}, fmt.Errorf("--bind: bind address %q has a zone", raw)
	}
	return addr, nil
}

func localForwardHost(addr netip.Addr) string {
	if addr == netip.AddrFrom4([4]byte{127, 0, 0, 1}) || addr.IsUnspecified() {
		return "localhost"
	}
	return addr.String()
}

func serverForwardHost(bind netip.Addr, t *endpoint) string {
	if !bind.IsUnspecified() {
		return localForwardHost(bind)
	}
	// ? Only the fixture's HTTP and Unix endpoints are supported.
	if u, err := t.url("/api/control"); err == nil {
		return u.Hostname()
	}
	if strings.HasPrefix(t.serverEndpoint(), "unix://") {
		return "localhost"
	}
	return bind.String()
}

// ? The clean module has no CLI tunnel type yet.
func forwardPort(t interface{ Addrs() []string }) (uint16, error) {
	addrs := t.Addrs()
	if len(addrs) != 1 {
		return 0, errors.New("the tunnel does not have exactly one forward")
	}
	addr, err := netip.ParseAddrPort(addrs[0])
	if err != nil {
		return 0, fmt.Errorf("the forward listens on %q, which has no port: %w", addrs[0], err)
	}
	return addr.Port(), nil
}
