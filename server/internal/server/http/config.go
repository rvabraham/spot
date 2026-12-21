package http

import (
	"context"
	"errors"
	"os"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/rvabraham/spot/server/internal/programresume/trust"
	"github.com/rvabraham/spot/server/internal/script/lualib"
)

type configState struct {
	mu                 sync.Mutex
	path               string
	pathErr            error
	exists             bool
	generation         uint64
	hash               string
	closed             bool
	runtime            lualib.Runtime
	resumeListeners    map[uint64]func()
	nextResumeListener uint64
}

type configDiagnostic struct {
	Severity string `json:"severity"`
	Message  string `json:"message"`
}

type configReloadResult struct {
	Generation  uint64             `json:"generation"`
	Diagnostics []configDiagnostic `json:"diagnostics"`
}

// SetConfigPath selects the explicit config before the fixture starts serving.
func (s *SessionControl) SetConfigPath(path string, err error) {
	s.config.mu.Lock()
	defer s.config.mu.Unlock()
	s.config.path, s.config.pathErr = path, err
}

func (s *SessionControl) ProgramResumePolicy() *trust.Policy {
	s.config.mu.Lock()
	defer s.config.mu.Unlock()
	return s.config.runtime.ResumePolicy()
}

func (s *SessionControl) SubscribeProgramResumePolicy(notify func()) func() {
	c := &s.config
	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		return func() {}
	}
	if c.resumeListeners == nil {
		c.resumeListeners = make(map[uint64]func())
	}
	c.nextResumeListener++
	id := c.nextResumeListener
	c.resumeListeners[id] = notify
	c.mu.Unlock()
	return func() {
		c.mu.Lock()
		delete(c.resumeListeners, id)
		c.mu.Unlock()
	}
}

func (c *configState) reloadLocked(ctx context.Context) configReloadResult {
	c.generation++
	result := configReloadResult{Generation: c.generation, Diagnostics: []configDiagnostic{}}
	var src []byte
	err := c.pathErr
	if err == nil {
		src, err = os.ReadFile(c.path)
		c.exists = err == nil
		if errors.Is(err, os.ErrNotExist) {
			err = nil
		}
	}
	if err == nil {
		load, cancel := context.WithTimeout(ctx, 5*time.Second)
		defer cancel()
		err = c.runtime.ReloadScripts(load, []lualib.Script{{Name: c.path, Source: string(src)}})
	}
	if err != nil {
		c.runtime.DisableResume()
		result.Diagnostics = append(result.Diagnostics, configDiagnostic{"error", err.Error()})
	} else {
		c.hash = hostHash(src)
	}
	return result
}

func (s *SessionControl) reloadConfig(ctx context.Context, _ struct{}) (any, error) {
	s.config.mu.Lock()
	if s.config.closed {
		s.config.mu.Unlock()
		return nil, errors.New("fixture server is closed")
	}
	result := s.config.reloadLocked(ctx)
	listeners := make([]func(), 0, len(s.config.resumeListeners))
	for _, notify := range s.config.resumeListeners {
		listeners = append(listeners, notify)
	}
	_, _ = s.events.Publish("keymap_changed", map[string]any{"generation": result.Generation, "hash": s.config.hash})
	s.config.mu.Unlock()
	for _, notify := range listeners {
		notify()
	}
	return result, nil
}

func (c *configState) close() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.closed = true
	c.resumeListeners = nil
	c.runtime.Close()
}

func (c *configState) status(preview bool) map[string]any {
	c.mu.Lock()
	defer c.mu.Unlock()
	hash := c.hash
	if preview && !c.exists {
		hash = ""
	}
	return map[string]any{"generation": c.generation, "hash": hash}
}

func (c *configState) keymap(instance string, preview bool) (keymapLayer, map[string]any) {
	c.mu.Lock()
	defer c.mu.Unlock()
	layer := functionLayer("config", &c.runtime)
	for key, action := range c.runtime.ActionBindings() {
		layer.Bindings = append(layer.Bindings, keyBinding{Keys: strings.Split(key, ">"), Action: action})
	}
	slices.SortFunc(layer.Bindings, func(a, b keyBinding) int { return slices.Compare(a.Keys, b.Keys) })
	hash := c.hash
	if preview && !c.exists {
		hash = ""
	}
	return layer, map[string]any{
		"path": c.path, "exists": c.exists, "generation": c.generation, "hash": hash, "instance_id": instance,
	}
}

func functionLayer(name string, runtime *lualib.Runtime) keymapLayer {
	layer := keymapLayer{Name: name}
	for _, key := range runtime.FunctionKeys() {
		layer.Bindings = append(layer.Bindings, keyBinding{Keys: strings.Split(key, ">"), Action: "client.key.forward"})
	}
	return layer
}
