//go:build !darwin

package cli

import "os"

func readProfilePolicy() (policyStore, []byte, error) {
	return policyStore{}, nil, os.ErrNotExist
}
