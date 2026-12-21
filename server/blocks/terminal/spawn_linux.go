package terminal

import (
	"log/slog"
	"os"
	"os/exec"
	"syscall"

	"github.com/creack/pty"
	"github.com/rvabraham/spot/server/sdk/apitypes"
)

func (c *Creator) startPTY(cmd *exec.Cmd, size *pty.Winsize, id apitypes.BlockID) (*os.File, func(), error) {
	group := c.newCgroup(id)
	if group == nil {
		file, err := pty.StartWithSize(cmd, size)
		return file, func() {}, err
	}
	remove := func() {
		if err := group.Remove(); err != nil {
			slog.Warn("remove terminal cgroup", "error", err)
		}
	}
	dir, err := group.OpenDir()
	if err != nil {
		remove()
		return nil, nil, err
	}
	defer dir.Close()
	if cmd.SysProcAttr == nil {
		cmd.SysProcAttr = &syscall.SysProcAttr{}
	}
	cmd.SysProcAttr.UseCgroupFD = true
	cmd.SysProcAttr.CgroupFD = int(dir.Fd())
	file, err := pty.StartWithSize(cmd, size)
	if err != nil {
		remove()
	}
	return file, remove, err
}
