package cli

import (
	"bufio"
	"context"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"

	control "github.com/rvabraham/spot/server/internal/server/http"
)

func (t *endpoint) openRemoteControl(ctx context.Context, address *url.URL, revisions ...int) (*control.ControlClient, error) {
	if !control.IsTailnetHost(address.Hostname()) {
		return control.OpenControl(ctx, address.String(), t.controlOptions(), revisions...)
	}
	local := (&endpoint{}).pairEndpoint()
	socket, ok := strings.CutPrefix(local.server, "unix://")
	if !ok || !socketExists(socket) {
		return control.OpenControl(ctx, address.String(), t.controlOptions(), revisions...)
	}
	dialer := &net.Dialer{}
	transport := &http.Transport{DisableKeepAlives: true, DialContext: func(ctx context.Context, network, destination string) (net.Conn, error) {
		host, port, err := net.SplitHostPort(destination)
		if err == nil && control.IsTailnetHost(host) {
			if conn, err := dialLocalTailnet(ctx, socket, host, port); err == nil {
				return conn, nil
			}
		}
		return dialer.DialContext(ctx, network, destination)
	}}
	return control.OpenTransportControl(ctx, address.String(), &http.Client{Transport: transport}, transport.CloseIdleConnections, revisions...)
}

type bufferedTailnetConn struct {
	net.Conn
	reader *bufio.Reader
}

func (c bufferedTailnetConn) Read(p []byte) (int, error) { return c.reader.Read(p) }

func dialLocalTailnet(ctx context.Context, socket, host, port string) (net.Conn, error) {
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	conn, err := (&net.Dialer{}).DialContext(ctx, "unix", socket)
	if err != nil {
		return nil, err
	}
	stop := context.AfterFunc(ctx, func() { _ = conn.Close() })
	accepted := false
	defer func() {
		stop()
		if !accepted {
			_ = conn.Close()
		}
	}()
	query := url.Values{"host": {host}, "port": {port}}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://localhost/api/tailnet/dial?"+query.Encode(), nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Connection", "Upgrade")
	req.Header.Set("Upgrade", control.TailnetDialProtocol)
	if err := req.Write(conn); err != nil {
		return nil, err
	}
	reader := bufio.NewReader(conn)
	resp, err := http.ReadResponse(reader, req)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode != http.StatusSwitchingProtocols || !strings.EqualFold(resp.Header.Get("Upgrade"), control.TailnetDialProtocol) || !stop() {
		return nil, fmt.Errorf("local tailnet dial: %s", resp.Status)
	}
	accepted = true
	return bufferedTailnetConn{Conn: conn, reader: reader}, nil
}
