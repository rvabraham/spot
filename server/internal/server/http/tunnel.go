package http

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/netip"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"

	"github.com/rvabraham/spot/server/internal/session"
	"github.com/rvabraham/spot/server/internal/streamrelay"
	"github.com/rvabraham/spot/server/sdk/apitypes"
)

const tunnelCreator = "com.superlogical.tunnel"

type tunnelInfo struct {
	Flavor        string `json:"flavor"`
	Target        string `json:"target,omitempty"`
	Address       string `json:"address,omitempty"`
	RequestedPath string `json:"requested_path,omitempty"`
	SSHAgent      bool   `json:"ssh_agent,omitempty"`
	ClientAddress string `json:"client_address,omitempty"`
	ClientTarget  string `json:"client_target,omitempty"`
	LastOwner     string `json:"last_owner,omitempty"`
	Connections   int    `json:"connections"`
}

type tunnelBlock struct {
	session  *session.Session
	id       apitypes.BlockID
	dialer   *streamrelay.Dialer
	listener *streamrelay.Listener
	served   chan struct{}
	agentDir string
	mu       sync.Mutex
	info     tunnelInfo
	pending  map[string]*tunnelPending
	active   map[*tunnelStream]string
}

type tunnelPending struct {
	owner string
	ready chan *tunnelStream
	lost  chan struct{}
}

func TunnelCreator() session.Option {
	return func(sess *session.Session) error {
		return sess.RegisterCreator(tunnelCreator, func(ctx context.Context, r session.BlockRecord) (session.BlockImplementation, error) {
			return startTunnel(ctx, sess, r)
		})
	}
}

func startTunnel(ctx context.Context, sess *session.Session, r session.BlockRecord) (*tunnelBlock, error) {
	var opt struct {
		Host          string `json:"host"`
		Address       string `json:"address"`
		Port          uint16 `json:"port"`
		Path          string `json:"path"`
		ClientAddress string `json:"client_address"`
		ClientTarget  string `json:"client_target"`
		SSHAgent      bool   `json:"ssh_agent"`
	}
	if err := json.Unmarshal(r.Options, &opt); err != nil {
		return nil, errors.New("bad_request: invalid tunnel options")
	}
	b := &tunnelBlock{session: sess, id: r.BlockID, pending: make(map[string]*tunnelPending), active: make(map[*tunnelStream]string)}
	b.info.RequestedPath = opt.Path
	network, address := "tcp", ""
	if opt.Path != "" {
		network, address = "unix", opt.Path
		if rest, ok := strings.CutPrefix(address, "~/"); ok {
			home, err := os.UserHomeDir()
			if err != nil {
				return nil, err
			}
			address = filepath.Join(home, rest)
		}
		if !filepath.IsAbs(address) || strings.ContainsRune(address, 0) {
			return nil, errors.New("bad_request: tunnel needs an absolute Unix path")
		}
	}
	switch r.Flavor {
	case tunnelCreator + ".dial":
		if network == "tcp" {
			if opt.Host == "" || opt.Port == 0 {
				return nil, errors.New("bad_request: tunnel needs a host and port")
			}
			address = net.JoinHostPort(opt.Host, strconv.Itoa(int(opt.Port)))
		}
		b.info.Flavor, b.info.Target, b.info.ClientAddress = "dial", address, opt.ClientAddress
		b.dialer = streamrelay.NewDialer(network, address)
	case tunnelCreator + ".listen":
		if opt.SSHAgent {
			dir, err := os.MkdirTemp("", "spot-agent-")
			if err != nil {
				return nil, err
			}
			b.agentDir = dir
			network, address = "unix", filepath.Join(dir, "agent")
			b.info.SSHAgent = true
		}
		if network == "tcp" {
			if opt.Address == "" {
				opt.Address = "127.0.0.1"
			}
			ip, err := netip.ParseAddr(opt.Address)
			if err != nil || !ip.IsLoopback() {
				return nil, errors.New("bad_request: fixture TCP tunnel listeners must bind loopback")
			}
			address = net.JoinHostPort(opt.Address, strconv.Itoa(int(opt.Port)))
		}
		ln, err := streamrelay.ListenPeer(ctx, network, address, b.requestStream, 32, blockDataTicketTTL)
		if err != nil {
			if b.agentDir != "" {
				_ = os.RemoveAll(b.agentDir)
			}
			return nil, err
		}
		b.info.Flavor, b.info.Address, b.info.ClientTarget = "listen", ln.Addr().String(), opt.ClientTarget
		if network == "unix" {
			b.info.Address = address
		}
		b.listener, b.served = ln, make(chan struct{})
		go func() {
			defer close(b.served)
			_ = ln.Serve(ctx)
		}()
	default:
		return nil, errors.New("bad_request: unknown tunnel flavor")
	}
	return b, nil
}

func (b *tunnelBlock) Close() error {
	if b.listener == nil {
		return nil
	}
	err := b.listener.Close()
	<-b.served
	if b.agentDir != "" {
		err = errors.Join(err, os.RemoveAll(b.agentDir))
	}
	return err
}

func (b *tunnelBlock) owner() string {
	if block, ok := b.session.Block(b.id); ok {
		return block.Owner()
	}
	return ""
}

// ? New terminals use the forwarded socket when present; existing shells
// retain the SSH_AUTH_SOCK they started with.
func forwardedAgent(sess *session.Session) string {
	for b := range sess.Blocks() {
		if b.Flavor() != tunnelCreator+".listen" {
			continue
		}
		var address string
		_ = sess.WithBlockImplementation(b.ID(), func(impl session.BlockImplementation) error {
			if tunnel, ok := impl.(*tunnelBlock); ok && tunnel.info.SSHAgent {
				address = tunnel.info.Address
			}
			return nil
		})
		if address != "" {
			return address
		}
	}
	return ""
}

func (b *tunnelBlock) SessionEvent(_ context.Context, event apitypes.SessionEventPayload) {
	change, ok := event.(apitypes.BlockOwnerChanged)
	if !ok {
		return
	}
	owner := b.owner()
	b.mu.Lock()
	if change.Owner != "" {
		b.info.LastOwner = change.Owner
	}
	var stale []*tunnelStream
	for stream, client := range b.active {
		if client != owner {
			stale = append(stale, stream)
		}
	}
	for ref, p := range b.pending {
		if p.owner != owner {
			delete(b.pending, ref)
			close(p.lost)
		}
	}
	b.mu.Unlock()
	for _, stream := range stale {
		_ = stream.Abort()
	}
}

func (b *tunnelBlock) CallAPI(_ context.Context, method string, _ json.RawMessage) (any, error) {
	if method != "info" {
		return nil, &session.MethodNotFoundError{Method: method}
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if owner := b.owner(); owner != "" {
		b.info.LastOwner = owner
	}
	info := b.info
	info.Connections = len(b.active)
	return info, nil
}

func (b *tunnelBlock) requestStream(ctx context.Context, peer net.Addr) (streamrelay.Stream, error) {
	owner := b.owner()
	if owner == "" {
		return nil, errors.New("tunnel has no owner")
	}
	ref := "conn:" + strings.TrimPrefix(apitypes.NewBlockID().String(), "block:")
	p := &tunnelPending{owner: owner, ready: make(chan *tunnelStream), lost: make(chan struct{})}
	b.mu.Lock()
	if owner != b.owner() {
		b.mu.Unlock()
		return nil, errors.New("tunnel owner changed")
	}
	b.pending[ref] = p
	b.mu.Unlock()
	defer func() {
		b.mu.Lock()
		delete(b.pending, ref)
		b.mu.Unlock()
	}()
	payload, _ := json.Marshal(map[string]string{"ref": ref, "peer": peer.String(), "client": owner})
	b.session.PublishBlockEvent(b.id, tunnelCreator, "connection_requested", payload)
	select {
	case stream := <-p.ready:
		return stream, nil
	case <-p.lost:
		return nil, errors.New("tunnel owner changed")
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

// Only the active owner can redeem a tunnel stream, including after a ticket
// has been issued but not yet used.
func (b *tunnelBlock) validateStream(client, ref string) error {
	if client == "" || client != b.owner() {
		return errors.New("forbidden: tunnel data requires block ownership")
	}
	if !strings.HasPrefix(ref, "conn:") || len(ref) == len("conn:") {
		return errors.New("bad_request: invalid tunnel connection reference")
	}
	if b.dialer == nil {
		if p := b.pending[ref]; p == nil || p.owner != client {
			return errors.New("not_found: no pending tunnel connection")
		}
	}
	return nil
}

func (b *tunnelBlock) ServeBlockData(ctx context.Context, ref string, raw io.ReadWriter) error {
	client, _ := ctx.Value(tunnelClientKey{}).(string)
	transport, ok := raw.(*dataStream)
	if !ok {
		return errors.New("not_supported: tunnel needs a byte stream")
	}
	stream := &tunnelStream{dataStream: transport, done: make(chan struct{})}
	b.mu.Lock()
	if err := b.validateStream(client, ref); err != nil {
		b.mu.Unlock()
		return err
	}
	p := b.pending[ref]
	delete(b.pending, ref)
	b.active[stream] = client
	b.mu.Unlock()
	defer func() {
		b.mu.Lock()
		delete(b.active, stream)
		b.mu.Unlock()
	}()
	stop := context.AfterFunc(ctx, func() { _ = stream.Abort() })
	defer stop()
	if b.dialer != nil {
		return b.dialer.Serve(ctx, stream)
	}
	select {
	case p.ready <- stream:
	case <-p.lost:
		return errors.New("tunnel owner changed")
	case <-ctx.Done():
		return ctx.Err()
	case <-stream.done:
		return nil
	}
	<-stream.done
	return nil
}

type tunnelClientKey struct{}

type tunnelStream struct {
	*dataStream
	done      chan struct{}
	once      sync.Once
	writeOnce sync.Once
	writeErr  error
}

func (s *tunnelStream) CloseWrite() error {
	s.writeOnce.Do(func() {
		s.writeErr = s.writer.CloseWrite()
		s.writer.writeClosed.Store(true)
	})
	return s.writeErr
}

func (s *tunnelStream) Close() error {
	s.once.Do(func() {
		close(s.done)
	})
	return nil
}

func (s *tunnelStream) Abort() error {
	err := s.conn.CloseNow()
	_ = s.Close()
	return err
}
