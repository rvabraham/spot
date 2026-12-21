package terminal

import (
	"errors"
	"log/slog"
	"os"
	"strings"
	"syscall"

	"github.com/rvabraham/spot/server/internal/cgroup"
	"github.com/rvabraham/spot/server/sdk/apitypes"
)

const terminalGroupPrefix = "terminal-"

type terminalCgroup struct {
	*cgroup.Group
	manager *cgroup.Manager
}

func (c *Creator) newCgroup(id apitypes.BlockID) *terminalCgroup {
	if c.Cgroups == nil || id.IsZero() {
		return nil
	}
	if err := c.Cgroups.Sweep(terminalGroupPrefix); err != nil {
		slog.Warn("sweep terminal cgroups", "error", err)
	}
	group, err := c.Cgroups.NewGroup(terminalGroupPrefix + strings.TrimPrefix(id.String(), "block:"))
	if err != nil {
		slog.Warn("create terminal cgroup", "error", err)
		return nil
	}
	return &terminalCgroup{Group: group, manager: c.Cgroups}
}

func (g *terminalCgroup) Remove() error {
	err := g.Group.Remove()
	if errors.Is(err, syscall.EBUSY) {
		err = nil
	}
	return errors.Join(err, g.manager.Sweep(terminalGroupPrefix))
}

func (g *terminalCgroup) Name() string                 { return g.Group.Name() }
func (g *terminalCgroup) Path() string                 { return g.Group.Path() }
func (g *terminalCgroup) ProcsPath() string            { return g.Group.ProcsPath() }
func (g *terminalCgroup) OpenDir() (*os.File, error)   { return g.Group.OpenDir() }
func (g *terminalCgroup) OpenProcs() (*os.File, error) { return g.Group.OpenProcs() }
