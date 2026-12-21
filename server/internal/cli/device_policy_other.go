//go:build !linux && !darwin

package cli

import "os"

func readPolicyFile(string) ([]byte, error) { return nil, os.ErrNotExist }
