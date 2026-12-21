package cgroup

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
)

type Manager struct {
	root string
	mu   sync.Mutex
	live map[string]struct{}
}

func Open(root string) (*Manager, error) {
	if !filepath.IsAbs(root) {
		return nil, errors.New("cgroup root must be absolute")
	}
	if _, err := os.Stat(filepath.Join(root, "cgroup.procs")); err != nil {
		return nil, err
	}
	return &Manager{root: root, live: make(map[string]struct{})}, nil
}

func (m *Manager) NewGroup(name string) (*Group, error) {
	if !validName(name) {
		return nil, fmt.Errorf("invalid cgroup name %q", name)
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	g := &Group{manager: m, name: name}
	if err := os.Mkdir(g.Path(), 0755); err != nil {
		return nil, err
	}
	m.live[name] = struct{}{}
	return g, nil
}

func (m *Manager) Sweep(prefix string) error {
	if !validName(prefix) {
		return fmt.Errorf("invalid cgroup prefix %q", prefix)
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	entries, err := os.ReadDir(m.root)
	if err != nil {
		return err
	}
	for _, entry := range entries {
		name := entry.Name()
		if _, ok := m.live[name]; ok || !entry.IsDir() || !validName(name) || !strings.HasPrefix(name, prefix) {
			continue
		}
		if removeErr := os.Remove(filepath.Join(m.root, name)); removeErr != nil &&
			!errors.Is(removeErr, syscall.EBUSY) && !errors.Is(removeErr, syscall.ENOTEMPTY) && !errors.Is(removeErr, os.ErrNotExist) {
			err = errors.Join(err, removeErr)
		}
	}
	return err
}

type Group struct {
	manager *Manager
	name    string
}

func (g *Group) Name() string                 { return g.name }
func (g *Group) Path() string                 { return filepath.Join(g.manager.root, g.name) }
func (g *Group) ProcsPath() string            { return filepath.Join(g.Path(), "cgroup.procs") }
func (g *Group) OpenDir() (*os.File, error)   { return os.Open(g.Path()) }
func (g *Group) OpenProcs() (*os.File, error) { return os.Open(g.ProcsPath()) }

func (g *Group) Remove() error {
	g.manager.mu.Lock()
	defer g.manager.mu.Unlock()
	if _, ok := g.manager.live[g.name]; !ok {
		return nil
	}
	delete(g.manager.live, g.name)
	err := os.Remove(g.Path())
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	return err
}

func validName(name string) bool {
	if len(name) == 0 || len(name) > 128 || name == "server" {
		return false
	}
	for _, c := range name {
		if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '-' || c == '_') {
			return false
		}
	}
	return true
}
