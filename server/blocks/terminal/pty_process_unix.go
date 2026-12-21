//go:build !windows

package terminal

import (
	"os/exec"

	"github.com/creack/pty"
	"github.com/rvabraham/spot/server/sdk/apitypes"
)

func (c *Creator) StartPTYProcess(cmd *exec.Cmd, size *pty.Winsize, id apitypes.BlockID) (*PTYProcess, error) {
	file, cleanup, err := c.startPTY(cmd, size, id)
	if err != nil {
		return nil, err
	}
	reader := NewPTYReader(file)
	file = reader.File()
	return &PTYProcess{reader, file, func(size *pty.Winsize) error { return pty.Setsize(file, size) }, cmd.Wait, cleanup}, nil
}
