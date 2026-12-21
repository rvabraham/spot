//go:build !linux

package cli

import "os"

func readPolicyFile(string) ([]byte, error) { return nil, os.ErrNotExist }
