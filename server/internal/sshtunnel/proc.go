package sshtunnel

import (
	"os"
	"os/exec"
)

func startProcess(cmd *exec.Cmd) error { return cmd.Start() }

func killProcess(process *os.Process) error {
	if process == nil {
		return os.ErrProcessDone
	}
	return process.Kill()
}
