//go:build !unix && !windows

package cli

import (
	"errors"
	"os"
	"os/exec"
)

func detachFixtureServer(*exec.Cmd) error {
	return errors.New("detached fixture servers require Unix")
}

func openDetachedServerLog(string) (*os.File, error) {
	return nil, errors.New("detached fixture servers require Unix")
}
