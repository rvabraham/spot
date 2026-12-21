//go:build unix

package sshtunnel

import (
	"os"
	"os/exec"
)

// ? Use the standard library's spawn handling rather than a Darwin-specific path.
func startProcess(cmd *exec.Cmd) error { return cmd.Start() }

func signalProcess(process *os.Process, signal os.Signal) error {
	if process == nil {
		return os.ErrProcessDone
	}
	return process.Signal(signal)
}
