package server

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"os"
	"sync"
	"time"

	"github.com/rvabraham/spot/server/internal/script/lualib"
)

type ConfigLoader struct {
	path    string
	runtime lualib.Runtime
	mu      sync.RWMutex
	status  ConfigStatus
}

func NewConfigLoader(path string) *ConfigLoader { return &ConfigLoader{path: path} }

type ServerConfigReloadInput struct{}

type ServerConfigReloadOutput struct {
	Generation  uint64             `json:"generation"`
	Diagnostics []ConfigDiagnostic `json:"diagnostics"`
}

type ConfigDiagnostic struct {
	Severity string `json:"severity"`
	Message  string `json:"message"`
}

type keymapChanged struct {
	Generation uint64 `json:"generation"`
	Hash       string `json:"hash"`
}

func (s *Server) ConfigLoader() *ConfigLoader { return s.config }

func (s *Server) configStatus() ConfigStatus {
	if s.config == nil {
		return ConfigStatus{}
	}
	s.config.mu.RLock()
	defer s.config.mu.RUnlock()
	return s.config.status
}

func (s *Server) registerConfigReload() {
	s.router.methods["server.config_reload"] = apiMethod{handler: typedHandler(s.serverConfigReload), local: true}
}

func (s *Server) serverConfigReload(ctx context.Context, _ ServerConfigReloadInput) (ServerConfigReloadOutput, error) {
	out, status, err := s.loadConfig(ctx)
	if err != nil {
		return out, err
	}
	s.emitEvent(keymapChanged{Generation: status.Generation, Hash: status.Hash})
	return out, nil
}

// ? The fixture reloads the Lua binding subset, not the native host list or resume rules.
func (s *Server) loadConfig(ctx context.Context) (ServerConfigReloadOutput, ConfigStatus, error) {
	s.loadMu.Lock()
	defer s.loadMu.Unlock()
	c := s.ConfigLoader()
	if c == nil || s.configClosed {
		return ServerConfigReloadOutput{}, ConfigStatus{}, errors.New("not_supported: no active config loader")
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.status.Generation++
	out := ServerConfigReloadOutput{Generation: c.status.Generation, Diagnostics: []ConfigDiagnostic{}}
	source, err := os.ReadFile(c.path)
	if errors.Is(err, os.ErrNotExist) {
		err = nil
	}
	if err == nil {
		loadCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
		defer cancel()
		err = c.runtime.ReloadScripts(loadCtx, []lualib.Script{{Name: c.path, Source: string(source)}})
	}
	if err != nil {
		out.Diagnostics = append(out.Diagnostics, ConfigDiagnostic{Severity: "error", Message: err.Error()})
	} else {
		hash := sha256.Sum256(source)
		c.status.Hash = hex.EncodeToString(hash[:])
	}
	return out, c.status, nil
}
