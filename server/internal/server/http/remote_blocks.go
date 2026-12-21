package http

import (
	"context"
	"encoding/json"
	"errors"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/rvabraham/spot/server/internal/session"
	"github.com/rvabraham/spot/server/internal/sessionapi"
	"github.com/rvabraham/spot/server/sdk/apitypes"
)

const remoteTerminalCreator = "com.superlogical.terminal"
const remoteFilesystemCreator = "com.superlogical.fs"
const remoteRequestTimeout = 5 * time.Second

type remoteSessionKey struct {
	local  *session.Session
	socket string
	hostID string
}

type remoteSessions struct {
	mu  sync.Mutex
	ids map[remoteSessionKey]apitypes.SessionID
}

func remoteSocket(endpoint string) string {
	path, _ := strings.CutPrefix(endpoint, "unix://")
	if filepath.IsAbs(path) {
		return path
	}
	return ""
}

func remoteCall(ctx context.Context, client *ControlClient, method string, input, output any) error {
	data, err := json.Marshal(input)
	if err != nil {
		return err
	}
	reply, err := client.Call(ctx, method, data)
	if err != nil || output == nil {
		return err
	}
	return json.Unmarshal(reply, output)
}

func (s *SessionControl) createRemoteBlock(ctx context.Context, sess *session.Session, spec sessionapi.BlockSpec) (*session.Block, error) {
	creator := remoteTerminalCreator
	switch spec.Flavor {
	case remoteTerminalCreator + ".shell":
	case remoteFilesystemCreator + ".browser":
		creator = remoteFilesystemCreator
	default:
		return nil, errors.New("the host has not been reached")
	}
	s.hosts.mu.Lock()
	var endpoints []string
	var expectedHost string
	for _, item := range s.hosts.items {
		if hostField(item, "id") == spec.Host {
			_ = json.Unmarshal(item["endpoints"], &endpoints)
			expectedHost = hostField(item, "host_id")
			break
		}
	}
	s.hosts.mu.Unlock()
	for _, endpoint := range endpoints {
		socket := remoteSocket(endpoint)
		if socket == "" {
			continue
		}
		attempt, cancel := context.WithTimeout(ctx, remoteRequestTimeout)
		client, hostID, err := s.openRemoteHost(attempt, socket, expectedHost)
		if err != nil {
			cancel()
			continue
		}
		block, err := s.registerRemoteBlock(attempt, sess, spec, creator, socket, hostID, client)
		cancel()
		return block, err
	}
	return nil, errors.New("the host has not been reached")
}

func (s *SessionControl) openRemoteHost(ctx context.Context, socket, expectedHost string) (_ *ControlClient, _ string, err error) {
	client, err := OpenUnixControl(ctx, socket, s.apiRevision)
	if err != nil {
		return nil, "", err
	}
	defer func() {
		if err != nil {
			_ = client.Close()
		}
	}()
	if err := remoteCall(ctx, client, "session.attach_all", attachAllArgs{EventScope: "session"}, nil); err != nil {
		return nil, "", err
	}
	var catalog struct {
		Creators []struct {
			Name   string `json:"name"`
			HostID string `json:"host_id"`
		} `json:"creators"`
	}
	if err := remoteCall(ctx, client, "block_creator.list", struct{}{}, &catalog); err != nil {
		return nil, "", err
	}
	var hostID string
	for _, creator := range catalog.Creators {
		if creator.Name == remoteTerminalCreator {
			hostID = creator.HostID
			if hostID == "" {
				var status struct {
					HostID string `json:"host_id"`
				}
				if err := remoteCall(ctx, client, "server.status", struct{}{}, &status); err != nil {
					return nil, "", err
				}
				hostID = status.HostID
			}
			break
		}
	}
	if hostID == "" || hostID == s.fixture.host || (expectedHost != "" && expectedHost != hostID) {
		return nil, "", errors.New("unexpected remote host identity")
	}
	return client, hostID, nil
}

func (r *remoteSessions) attach(ctx context.Context, client *ControlClient, key remoteSessionKey) (sessionTarget, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	target := sessionTarget{SessionID: r.ids[key]}
	if !target.SessionID.IsZero() {
		err := remoteCall(ctx, client, "session.attach", target, nil)
		var reply *controlError
		if !errors.As(err, &reply) || (reply.Code != "session_not_found" && reply.Code != "not_found") {
			return target, err
		}
	}
	label := []rune(key.local.Label())
	const suffix = " (remote)"
	if len(label) > 128-len(suffix) {
		label = label[:128-len(suffix)]
	}
	if err := remoteCall(ctx, client, "session.create", createSessionArgs{Label: apitypes.Label(string(label) + suffix)}, &target); err != nil {
		return sessionTarget{}, err
	}
	if target.SessionID.IsZero() {
		return sessionTarget{}, errors.New("remote server did not return a session ID")
	}
	if r.ids == nil {
		r.ids = make(map[remoteSessionKey]apitypes.SessionID)
	}
	if r.ids[key].IsZero() {
		go r.release(key)
	}
	r.ids[key] = target.SessionID
	return target, remoteCall(ctx, client, "session.attach", target, nil)
}

func (r *remoteSessions) release(key remoteSessionKey) {
	<-key.local.Done()
	r.mu.Lock()
	id := r.ids[key]
	delete(r.ids, key)
	r.mu.Unlock()
	ctx, cancel := context.WithTimeout(context.Background(), remoteRequestTimeout)
	defer cancel()
	data, _ := json.Marshal(sessionTarget{SessionID: id})
	_, _ = CallUnix(ctx, key.socket, "session.destroy", data)
}

func (s *SessionControl) registerRemoteBlock(ctx context.Context, sess *session.Session, spec sessionapi.BlockSpec, creator, socket, hostID string, client *ControlClient) (*session.Block, error) {
	key := remoteSessionKey{sess, socket, hostID}
	record := session.BlockRecord{BlockID: apitypes.NewBlockID(), CreatorName: creator, Flavor: spec.Flavor,
		Label: spec.Label, Host: spec.Host, HostID: hostID, Options: spec.Options}
	var proxy *remoteTerminal
	block, err := sess.RegisterRemoteBlock(ctx, record, func(blockCtx context.Context, _ session.BlockRecord) (session.BlockImplementation, error) {
		target, err := s.remote.attach(blockCtx, client, key)
		if err != nil {
			return nil, err
		}
		in := struct {
			sessionTarget
			Flavor  string          `json:"flavor"`
			Label   apitypes.Label  `json:"label,omitempty"`
			Options json.RawMessage `json:"options,omitempty"`
		}{target, spec.Flavor, spec.Label, spec.Options}
		var out blockTarget
		if err := remoteCall(blockCtx, client, "session.new_block", in, &out); err != nil {
			return nil, err
		}
		if out.BlockID.IsZero() {
			return nil, errors.New("remote server did not return a block ID")
		}
		proxy = &remoteTerminal{
			ctx: blockCtx, socket: socket, events: client,
			target: blockTarget{sessionTarget: target, BlockID: out.BlockID},
		}
		return proxy, nil
	})
	if err != nil {
		_ = client.Close()
		return nil, err
	}
	go proxy.relay(sess, block.ID())
	return block, nil
}

type remoteTerminal struct {
	ctx    context.Context
	socket string
	events *ControlClient
	target blockTarget
}

func (b *remoteTerminal) Close() error {
	_ = b.events.Close()
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	_, _ = b.call(ctx, "block.close", b.target)
	return nil
}

func (b *remoteTerminal) call(ctx context.Context, method string, input any) (json.RawMessage, error) {
	data, err := json.Marshal(input)
	if err != nil {
		return nil, err
	}
	return CallUnixAttached(ctx, b.socket, b.target.SessionID.String(), method, data)
}

func (b *remoteTerminal) CallAPI(ctx context.Context, method string, args json.RawMessage) (any, error) {
	input := struct {
		blockTarget
		Method string          `json:"method"`
		Args   json.RawMessage `json:"args,omitempty"`
	}{b.target, method, args}
	if method == "drag" || method == "drop" {
		return b.callDrop(ctx, method, input)
	}
	return b.call(ctx, "block.method", input)
}

func (b *remoteTerminal) BlockInput(ctx context.Context, kind string, payload json.RawMessage) error {
	_, err := b.call(ctx, "block.event", struct {
		blockTarget
		Event controlEvent `json:"event"`
	}{b.target, controlEvent{Type: kind, Payload: payload}})
	return err
}

func (b *remoteTerminal) relay(sess *session.Session, localID apitypes.BlockID) {
	for {
		ev, err := b.events.ReadEvent(b.ctx)
		if err != nil {
			break
		}
		var message struct {
			sessionTarget
			Event controlEvent `json:"event"`
		}
		if json.Unmarshal(ev.Payload, &message) != nil || message.SessionID != b.target.SessionID {
			continue
		}
		if ev.Method == "session_destroyed" {
			break
		}
		if ev.Method != "session_event" {
			continue
		}
		var payload struct {
			BlockID apitypes.BlockID `json:"block_id"`
			Name    string           `json:"name"`
			Payload json.RawMessage  `json:"payload"`
			Event   controlEvent     `json:"event"`
		}
		if json.Unmarshal(message.Event.Payload, &payload) != nil || payload.BlockID != b.target.BlockID {
			continue
		}
		switch message.Event.Type {
		case "block_event":
			if payload.Name == "" {
				payload.Name, payload.Payload = payload.Event.Type, payload.Event.Payload
			}
			if payload.Name != "" {
				sess.PublishBlockEvent(localID, remoteTerminalCreator, payload.Name, payload.Payload)
			}
		case "block_closed":
			_, _ = sess.CloseBlockTiled(localID)
			return
		}
	}
	if b.ctx.Err() == nil {
		_, _ = sess.CloseBlockTiled(localID)
	}
}
