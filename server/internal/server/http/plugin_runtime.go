package http

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/rvabraham/spot/server/internal/buildversion"
	"github.com/rvabraham/spot/server/internal/script/lualib"
	"github.com/rvabraham/spot/server/internal/server"
	"github.com/rvabraham/spot/server/internal/session"
	"github.com/rvabraham/spot/server/internal/sessionapi"
	"github.com/rvabraham/spot/server/sdk/apitypes"
)

type pluginCreator struct {
	Name        string `json:"name"`
	DataStreams bool   `json:"data_streams"`
	sessionapi.CreatorDetails
	API struct {
		Methods session.CreatorAPIDescriptor `json:"methods,omitempty"`
	} `json:"api"`
}

type pluginRuntime struct {
	mu                   sync.RWMutex
	plugins              []*blockPlugin
	logger               *slog.Logger
	state, scratch, host string
	saved, closed        bool
	wg                   sync.WaitGroup
	events               *server.EventBus
	generation           atomic.Uint64
}

type blockPlugin struct {
	mu                        sync.Mutex
	runtime                   *pluginRuntime
	decl                      lualib.PluginDeclaration
	process                   *pluginProcess
	data                      *pluginDataEndpoint
	creators                  []pluginCreator
	version, failure, scratch string
	restarts                  int
	restarting                bool
	blocks                    map[*pluginBlock]struct{}
}

func (s *SessionControl) LoadPlugins(ctx context.Context, stateDir string, logger *slog.Logger) error {
	if s.apiRevision != PreviewRevision {
		return nil
	}
	declarations, diagnostics := s.config.runtime.Plugins()
	for _, diagnostic := range diagnostics {
		logger.Warn("invalid block plugin declaration", "plugin", diagnostic.Name, "error", diagnostic.Message)
	}
	if len(declarations) == 0 {
		return nil
	}
	tmp := ""
	if runtime.GOOS == "darwin" {
		tmp = "/tmp"
	}
	scratch, err := os.MkdirTemp(tmp, "spot-plugins-")
	if err != nil {
		return err
	}
	r := &s.plugins
	r.logger, r.scratch, r.host = logger, scratch, s.fixture.host
	r.events = s.events
	r.state, r.saved = filepath.Join(stateDir, "plugins", "state"), stateDir != ""
	if !r.saved {
		r.state = filepath.Join(scratch, "state")
	}
	probe, err := session.New(s.options...)
	if err != nil {
		return err
	}
	names := probe.CreatorNames()
	probe.Close()
	for _, decl := range declarations {
		p := &blockPlugin{runtime: r, decl: decl, blocks: make(map[*pluginBlock]struct{})}
		r.plugins = append(r.plugins, p)
		if !decl.Enabled {
			continue
		}
		if err := p.start(ctx); err != nil {
			p.failure = err.Error()
			logger.Warn("could not start block plugin", "plugin", decl.Name, "error", err)
			continue
		}
		var creators []*session.Creator
		p.creators = slices.DeleteFunc(p.creators, func(c pluginCreator) bool {
			if strings.TrimSpace(c.Title) == "" || strings.TrimSpace(c.Description) == "" || slices.Contains(names, c.Name) {
				return true
			}
			flavors := make(map[string]session.CreatorFlavor)
			for _, flavor := range c.Flavors {
				flavors[flavor.Name] = session.CreatorFlavor{Title: flavor.Title, Description: flavor.Description, Spec: flavor.Options}
			}
			factory := session.NewCreator(c.Name, p.create, session.CreatorInfo{Title: c.Title, Description: c.Description, HostID: r.host}, flavors, c.API.Methods).WithRestore(p.create)
			check, err := session.New(session.WithCreators(factory))
			if err != nil {
				logger.Warn("invalid plugin creator", "plugin", decl.Name, "creator", c.Name, "error", err)
				return true
			}
			check.Close()
			names = append(names, c.Name)
			creators = append(creators, factory)
			return false
		})
		s.options = append(s.options, session.WithCreators(creators...))
	}
	return nil
}

func (p *blockPlugin) start(ctx context.Context) error {
	state := filepath.Join(p.runtime.state, p.decl.Name)
	if err := os.MkdirAll(state, 0700); err != nil {
		return err
	}
	scratch, err := os.MkdirTemp(p.runtime.scratch, p.decl.Name+"-")
	if err != nil {
		return err
	}
	hello := pluginMessage{"type": "hello", "api_revision": PreviewRevision, "rex_version": buildversion.Or("fixture"),
		"name": p.decl.Name, "host_id": p.runtime.host, "state_dir": state, "scratch_dir": scratch, "sessions_saved": p.runtime.saved}
	data, err := listenPluginData(filepath.Join(p.runtime.scratch, filepath.Base(scratch)[len(p.decl.Name):]+".sock"))
	if err != nil {
		_ = os.RemoveAll(scratch)
		return err
	}
	hello["data_endpoint"] = data.listener.Addr().String()
	if len(p.decl.Settings) != 0 {
		hello["settings"] = p.decl.Settings
	}
	proc, welcome, err := startPlugin(ctx, p.decl, hello, os.Stderr, data.receive)
	if err != nil {
		data.close()
		_ = os.RemoveAll(scratch)
		return err
	}
	var creators []pluginCreator
	if len(welcome.Creators) != 0 {
		if err := json.Unmarshal(welcome.Creators, &creators); err != nil {
			data.close()
			proc.shutdown(time.Second, false)
			_ = os.RemoveAll(scratch)
			return err
		}
	}
	if p.restarts == 0 {
		p.creators = creators
	}
	p.process, p.version, p.scratch, p.failure = proc, welcome.Version, scratch, ""
	p.data = data
	return nil
}

func (p *blockPlugin) stop(stopping bool) {
	if p.process != nil {
		p.data.close()
		p.process.shutdown(time.Second, stopping)
		p.process = nil
		_ = os.RemoveAll(p.scratch)
	}
}

func (r *pluginRuntime) close() {
	r.mu.Lock()
	r.closed = true
	r.mu.Unlock()
	r.wg.Wait()
	for _, p := range r.plugins {
		p.mu.Lock()
		p.stop(true)
		p.mu.Unlock()
	}
	if r.scratch != "" {
		_ = os.RemoveAll(r.scratch)
	}
}

func (r *pluginRuntime) status() []map[string]any {
	result := make([]map[string]any, 0, len(r.plugins))
	for _, p := range r.plugins {
		p.mu.Lock()
		info := map[string]any{"name": p.decl.Name}
		if p.process != nil {
			select {
			case <-p.process.done:
				info["error"] = "plugin exited"
			default:
				info["pid"], info["version"] = p.process.cmd.Process.Pid, p.version
			}
		}
		if !p.decl.Enabled {
			info["disabled"] = true
		}
		if p.failure != "" {
			info["error"] = p.failure
		}
		if p.restarts != 0 {
			info["restarts"] = p.restarts
		}
		if len(p.creators) != 0 {
			names := make([]string, 0, len(p.creators))
			for _, c := range p.creators {
				names = append(names, c.Name)
			}
			info["creators"] = names
		}
		result = append(result, info)
		p.mu.Unlock()
	}
	return result
}

func (r *pluginRuntime) listCreators(items []map[string]any) {
	for _, p := range r.plugins {
		p.mu.Lock()
		for _, creator := range p.creators {
			for _, item := range items {
				if item["name"] != creator.Name {
					continue
				}
				flavors := slices.Clone(creator.Flavors)
				for i := range flavors {
					flavor := &flavors[i]
					flavor.Flavor = creator.Name + "." + flavor.Name
					if len(flavor.Options) == 0 {
						flavor.Options = json.RawMessage("true")
					}
				}
				item["host_id"], item["flavors"], item["api"], item["plugin"] = r.host, flavors, creator.API, p.decl.Name
			}
		}
		p.mu.Unlock()
	}
}

func (s *SessionControl) restartPreviewPlugin(_ context.Context, in struct {
	Name string `json:"name"`
}) (any, error) {
	if in.Name == "" {
		return nil, previewError("bad_request", "name is required: use the plugin's name as server.status lists it")
	}
	r := &s.plugins
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.closed {
		return nil, errors.New("server is closing")
	}
	for _, p := range r.plugins {
		if p.decl.Name != in.Name {
			continue
		}
		if !p.decl.Enabled {
			return nil, previewError("plugin_disabled", "block plugin %q is disabled", in.Name)
		}
		if !p.restarting {
			p.restarting = true
			r.wg.Add(1)
			go func() {
				defer r.wg.Done()
				p.mu.Lock()
				err := p.restart()
				if err != nil {
					p.failure = err.Error()
					r.logger.Warn("block plugin restart failed", "plugin", p.decl.Name, "error", err)
				}
				p.mu.Unlock()
				if err == nil {
					payload := map[string]uint64{"generation": r.generation.Add(1)}
					_, _ = r.events.Publish("plugins_changed", payload)
					_, _ = r.events.Publish("block_creators_changed", payload)
				}
				r.mu.Lock()
				p.restarting = false
				r.mu.Unlock()
			}()
		}
		return struct{}{}, nil
	}
	return nil, previewError("plugin_not_found", "there is no block plugin named %q: server.status lists the plugins that the configuration file declares", in.Name)
}

func (p *blockPlugin) restart() error {
	ctx := context.Background()
	for b := range p.blocks {
		if !b.online {
			continue
		}
		snapshot, err := b.snapshot(ctx)
		if err != nil {
			return err
		}
		b.snapshotData = snapshot
	}
	for b := range p.blocks {
		b.online = false
		b.session.SetBlockAvailability(b.record.BlockID, &apitypes.BlockAvailability{
			State: "unavailable", Reason: "plugin_restarting", Message: "the plugin is restarting",
		})
	}
	p.stop(false)
	p.restarts++
	if err := p.start(ctx); err != nil {
		return err
	}
	var errs []error
	for b := range p.blocks {
		b.session.SetBlockAvailability(b.record.BlockID, &apitypes.BlockAvailability{
			State: "unavailable", Reason: "restoring", Message: "the block is being restored",
		})
		if err := b.open(ctx, nil, true); err != nil {
			errs = append(errs, err)
		} else {
			b.session.SetBlockAvailability(b.record.BlockID, nil)
		}
	}
	return errors.Join(errs...)
}

type pluginBlock struct {
	plugin       *blockPlugin
	session      *session.Session
	record       session.BlockRecord
	snapshotData []byte
	online       bool
	eventSeq     uint64
	attached     bool
	focused      bool
}

func hasPluginBlock(sess *session.Session) bool {
	for block := range sess.Blocks() {
		var plugin bool
		_ = sess.WithBlockImplementation(block.ID(), func(impl session.BlockImplementation) error {
			_, plugin = impl.(*pluginBlock)
			return nil
		})
		if plugin {
			return true
		}
	}
	return false
}

func (p *blockPlugin) create(ctx context.Context, record session.BlockRecord) (session.BlockImplementation, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	sess, request := session.BlockFactoryContext(ctx)
	block := &pluginBlock{plugin: p, session: sess, record: record, snapshotData: record.Snapshot}
	block.record.Snapshot = nil
	if err := block.open(ctx, request, len(record.Snapshot) != 0); err != nil {
		return nil, err
	}
	p.blocks[block] = struct{}{}
	return block, nil
}

func (b *pluginBlock) open(ctx, caller context.Context, restore bool) error {
	p := b.plugin
	if p.process == nil {
		return errors.New("plugin is not running")
	}
	msg := pluginMessage{"type": "block.create", "session_id": b.session.ID(), "block_id": b.record.BlockID,
		"creator": b.record.CreatorName, "flavor": strings.TrimPrefix(b.record.Flavor, b.record.CreatorName+".")}
	if len(b.record.Options) != 0 {
		msg["options"] = b.record.Options
	}
	if restore {
		msg["type"] = "block.restore"
		dir, err := unpackPluginSnapshot(p.scratch, b.snapshotData)
		if err != nil {
			return err
		}
		if dir != "" {
			msg["dir"] = dir
			defer os.RemoveAll(dir)
		}
	} else if c := pluginCaller(caller); c != nil {
		msg["caller"] = c
	}
	_, err := p.process.request(ctx, 30*time.Second, msg)
	if err != nil {
		return err
	}
	b.online, b.snapshotData = true, nil
	b.eventSeq, b.attached = 0, false
	return nil
}

func (b *pluginBlock) sendEvent(ctx context.Context, kind string, payload any) error {
	b.eventSeq++
	return b.plugin.process.send(ctx, pluginMessage{
		"type": "block.event", "block_id": b.record.BlockID, "seq": b.eventSeq,
		"event": pluginMessage{"type": kind, "payload": payload},
	})
}

func (b *pluginBlock) BlockInput(ctx context.Context, kind string, payload json.RawMessage) error {
	b.plugin.mu.Lock()
	defer b.plugin.mu.Unlock()
	if !b.online {
		return session.ErrBlockNotFound
	}
	return b.sendEvent(ctx, kind, payload)
}

func (b *pluginBlock) SessionEvent(ctx context.Context, event apitypes.SessionEventPayload) {
	b.plugin.mu.Lock()
	defer b.plugin.mu.Unlock()
	if !b.online {
		return
	}
	switch e := event.(type) {
	case apitypes.SessionViewChanged:
		if !b.attached {
			b.attached = true
			_ = b.sendEvent(ctx, "session_attached", map[string]any{"session_id": b.session.ID(), "block_id": b.record.BlockID})
		}
		focused := b.session.FocusedPlace().BlockID == b.record.BlockID
		if b.focused != focused {
			b.focused = focused
			action := "out"
			if focused {
				action = "in"
			}
			_ = b.sendEvent(ctx, "focus", map[string]string{"action": action})
		}
		_ = b.sendEvent(ctx, "session_view_changed", struct{}{})
	case apitypes.BlockClientConnected:
		_ = b.sendEvent(ctx, "client_connected", map[string]string{"client_id": e.ClientID})
	}
}

func pluginCaller(ctx context.Context) any {
	if ctx != nil {
		if scope, _ := ctx.Value(connectionKey{}).(*connectionScope); scope != nil {
			return map[string]any{"client_id": scope.id, "principal": principalFor(ctx)}
		}
	}
	return nil
}

func (b *pluginBlock) CallAPI(ctx context.Context, method string, args json.RawMessage) (any, error) {
	p := b.plugin
	p.mu.Lock()
	defer p.mu.Unlock()
	for _, c := range p.creators {
		if c.Name == b.record.CreatorName {
			if _, ok := c.API.Methods[method]; !ok {
				return nil, &session.MethodNotFoundError{Method: method}
			}
			break
		}
	}
	if !b.online {
		return nil, errors.New("plugin block is unavailable")
	}
	msg := pluginMessage{"type": "block.call", "block_id": b.record.BlockID, "method": method}
	if c := pluginCaller(ctx); c != nil {
		msg["caller"] = c
	}
	if len(args) != 0 {
		msg["args"] = args
	}
	return p.process.request(ctx, 30*time.Second, msg)
}

func (b *pluginBlock) Close() error {
	p := b.plugin
	p.mu.Lock()
	defer p.mu.Unlock()
	delete(p.blocks, b)
	if !b.online {
		return nil
	}
	b.online = false
	_, err := p.process.request(context.Background(), 5*time.Second, pluginMessage{"type": "block.close", "block_id": b.record.BlockID})
	return err
}

func (b *pluginBlock) Snapshot(ctx context.Context, dst io.Writer) error {
	b.plugin.mu.Lock()
	defer b.plugin.mu.Unlock()
	data, err := b.snapshot(ctx)
	if err != nil {
		return fmt.Errorf("plugin block %s: %w", b.record.BlockID, err)
	}
	_, err = dst.Write(data)
	return err
}

func (b *pluginBlock) snapshot(ctx context.Context) ([]byte, error) {
	p := b.plugin
	if !b.online {
		return b.snapshotData, nil
	}
	dir, err := os.MkdirTemp(p.scratch, "snapshot-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(dir)
	_, err = p.process.request(ctx, 10*time.Second, pluginMessage{"type": "block.snapshot", "block_id": b.record.BlockID, "dir": dir})
	if err != nil {
		return nil, err
	}
	return packPluginSnapshot(dir)
}
