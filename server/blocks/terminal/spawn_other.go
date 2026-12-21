//go:build !linux && !windows

package terminal

import (
	"os"
	"os/exec"

	"github.com/creack/pty"
	"github.com/rvabraham/spot/server/sdk/apitypes"
)

func (*Creator) startPTY(cmd *exec.Cmd, size *pty.Winsize, _ apitypes.BlockID) (*os.File, func(), error) {
	file, err := pty.StartWithSize(cmd, size)
	return file, func() {}, err
}
