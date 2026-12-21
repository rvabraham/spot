package cli

import (
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/spf13/cobra"
)

type forwardOneFlags struct {
	bind    string
	port    uint16
	session string
}

func (f *forwardOneFlags) register(cmd *cobra.Command) {
	cmd.Flags().StringVarP(&f.bind, "bind", "b", "127.0.0.1", "listen on ADDRESS")
	cmd.Flags().Uint16VarP(&f.port, "port", "p", 0, "listen on PORT")
	cmd.Flags().StringVarP(&f.session, "session", "s", "", "keep the forward in SESSION")
}

func (f *forwardOneFlags) parse(raw string) (forwardTarget, netip.Addr, error) {
	addr, err := f.check()
	if err != nil {
		return forwardTarget{}, addr, err
	}
	target, err := parseForwardTarget(raw)
	return target, addr, err
}

func (f *forwardOneFlags) check() (netip.Addr, error) {
	return parseForwardBind(f.bind)
}

func (t *endpoint) newForwardOpenCommand() *cobra.Command {
	var f forwardOneFlags
	var urlOnly bool
	cmd := &cobra.Command{Use: "open URL|PORT|BLOCK", Args: cobra.ExactArgs(1), RunE: func(cmd *cobra.Command, args []string) error {
		return t.openForward(cmd, &f, args[0], urlOnly)
	}}
	f.register(cmd)
	cmd.Flags().BoolVar(&urlOnly, "url-only", false, "only print the rewritten URL")
	return cmd
}

func isForwardBlockQuery(value string) bool {
	if value == "" || strings.Contains(value, ":") {
		return false
	}
	return strings.ContainsFunc(value, func(r rune) bool { return r < '0' || r > '9' })
}

func (t *endpoint) openForward(cmd *cobra.Command, f *forwardOneFlags, raw string, urlOnly bool) error {
	target, bind, err := f.parse(raw)
	session := f.session
	if err != nil && isForwardBlockQuery(raw) {
		if bind.IsValid() {
			target, session, err = t.forwardBlockTarget(cmd, session, raw)
		}
	}
	if err != nil {
		return err
	}
	spec := forwardSpec{listen: netip.AddrPortFrom(bind, f.port).String(), connect: net.JoinHostPort(target.host, strconv.Itoa(int(target.port)))}
	return t.forwardRun(cmd, session, []forwardSpec{spec}, func(addr net.Addr) error {
		tcp, ok := addr.(*net.TCPAddr)
		if !ok {
			return fmt.Errorf("forward has no TCP address: %s", addr)
		}
		address := target.at(localForwardHost(bind), uint16(tcp.Port))
		if _, err := fmt.Fprintln(cmd.OutOrStdout(), address); err != nil || urlOnly {
			return err
		}
		return openURL(cmd.Context(), address)
	})
}

type blockListener struct {
	host    string
	port    uint16
	process string
}

func (l blockListener) target() (forwardTarget, error) {
	return parseForwardTarget(net.JoinHostPort(l.host, strconv.Itoa(int(l.port))))
}

func (t *endpoint) forwardBlockTarget(cmd *cobra.Command, session, query string) (forwardTarget, string, error) {
	ids, err := t.listSessionIDs(cmd, session, false)
	if err != nil {
		return forwardTarget{}, "", err
	}
	lookup := placementLookup{endpoint: t, cmd: cmd, session: ids[0]}
	id, err := lookup.block(query, "")
	if err != nil {
		return forwardTarget{}, "", err
	}
	input, _ := json.Marshal(map[string]string{"session_id": ids[0], "block_id": id})
	raw, err := t.callAPIMethod(cmd, ids[0], "com.superlogical.terminal.ports", input)
	if err != nil {
		if confirmSessionGone(err) {
			err = forwardSessionGoneError(ids[0], err)
		}
		return forwardTarget{}, "", err
	}
	listeners, err := blockListeners(raw)
	if err != nil {
		return forwardTarget{}, "", err
	}
	forward, err := chooseBlockListener(listeners)
	return forward, ids[0], err
}

func confirmSessionGone(err error) bool {
	return err != nil && (err.Error() == "session_not_found" || strings.HasPrefix(err.Error(), "session_not_found:"))
}

func chooseBlockListener(listeners []blockListener) (forwardTarget, error) {
	switch len(listeners) {
	case 0:
		return forwardTarget{}, errors.New("no TCP port is listening in the terminal")
	case 1:
		return listeners[0].target()
	default:
		var choices []string
		for _, l := range listeners {
			choices = append(choices, net.JoinHostPort(l.host, strconv.Itoa(int(l.port)))+" "+l.process)
		}
		return forwardTarget{}, fmt.Errorf("more than one TCP port is listening in the terminal: %s", strings.Join(choices, ", "))
	}
}

type listenerProcess struct {
	PID                 int
	Script, Argv0, Name string
}

// ? Truncation is detected, but the fixture does not fetch the blob.
func blockListeners(raw json.RawMessage) ([]blockListener, error) {
	var reply struct {
		Status    string
		Truncated bool
		Processes []listenerProcess
		Ports     []struct {
			Address, Protocol string
			Port              uint16
			PID               int
		}
	}
	if err := json.Unmarshal(raw, &reply); err != nil {
		return nil, err
	}
	if reply.Status == "unsupported" || reply.Truncated {
		return nil, errors.New("a complete terminal port list is unavailable")
	}
	names := map[int]string{}
	for _, process := range reply.Processes {
		names[process.PID] = processLabel(process)
	}
	var listeners []blockListener
	seen := map[netip.AddrPort]bool{}
	for _, port := range reply.Ports {
		addr, err := netip.ParseAddr(port.Address)
		if err != nil || port.Protocol != "tcp" || port.Port == 0 {
			continue
		}
		host := blockListenerHost(addr)
		key := netip.AddrPortFrom(host, port.Port)
		if !seen[key] {
			seen[key] = true
			listeners = append(listeners, blockListener{host.String(), port.Port, names[port.PID]})
		}
	}
	return listeners, nil
}

func blockListenerHost(addr netip.Addr) netip.Addr {
	if addr.IsUnspecified() {
		if addr.Is4() {
			return netip.AddrFrom4([4]byte{127, 0, 0, 1})
		}
		return netip.IPv6Loopback()
	}
	return addr.Unmap()
}

func processLabel(process listenerProcess) string {
	for _, name := range []string{process.Script, process.Argv0, process.Name} {
		if name != "" {
			return filepath.Base(name)
		}
	}
	return ""
}
