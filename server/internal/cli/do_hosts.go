package cli

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"slices"
	"strings"

	"github.com/spf13/cobra"
)

type rawInvoker interface {
	InvokeRaw(context.Context, string, json.RawMessage) (json.RawMessage, error)
}

type hostInvoker struct {
	rawInvoker
	io.Closer
}

func (h hostInvoker) Close() error { return h.Closer.Close() }

func (h hostInvoker) InvokeRaw(ctx context.Context, method string, payload json.RawMessage) (json.RawMessage, error) {
	return h.rawInvoker.InvokeRaw(ctx, method, payload)
}

type scriptHosts struct {
	base  endpoint
	hosts []hostRecord
}

func newScriptHosts(base endpoint, hosts []hostRecord) *scriptHosts {
	return &scriptHosts{base: base, hosts: hosts}
}

func (h *scriptHosts) ServerNames() []string {
	var names []string
	for _, host := range h.hosts {
		if label := host.field("label"); label != "" {
			names = append(names, label)
		}
	}
	slices.Sort(names)
	return names
}

func (h *scriptHosts) ResolveServer(name string) (hostRecord, error) {
	for _, host := range h.hosts {
		if strings.EqualFold(host.field("label"), name) {
			return host, nil
		}
	}
	return nil, fmt.Errorf("host %q not found", name)
}

// ? Reuses fixture host probing, without native identity or route caching.
func (h *scriptHosts) OpenServer(ctx context.Context, name string) (hostInvoker, error) {
	host, err := h.ResolveServer(name)
	if err != nil {
		return hostInvoker{}, err
	}
	status := h.base.checkHost(ctx, host)
	if status.Endpoint == "" || status.Detail != "" {
		return hostInvoker{}, fmt.Errorf("no verified endpoint for host %q", name)
	}
	target := h.base
	target.server = status.Endpoint
	if _, _, err := net.SplitHostPort(target.server); err == nil {
		target.server = "http://" + target.server
	}
	client, err := target.connect(ctx)
	if err != nil {
		return hostInvoker{}, err
	}
	return hostInvoker{rawInvoker: controlInvoker{call: client.Call}, Closer: client}, nil
}

type controlInvoker struct {
	call func(context.Context, string, json.RawMessage) (json.RawMessage, error)
}

func (c controlInvoker) InvokeRaw(ctx context.Context, method string, input json.RawMessage) (json.RawMessage, error) {
	return c.call(ctx, method, input)
}

func (r actionRun) luaTarget(t *endpoint, cmd *cobra.Command) (targetCandidate, error) {
	var result targetCandidate
	if r.block == "" && r.session == "" {
		return result, nil
	}
	ids, err := t.listSessionIDs(cmd, r.session, false)
	if err != nil {
		return result, err
	}
	result.Session = ids[0]
	if r.block != "" {
		lookup := placementLookup{endpoint: t, cmd: cmd, session: result.Session}
		result.Block, err = lookup.block(r.block, r.window)
	}
	return result, err
}
