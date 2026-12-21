package filesystem

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// ? The compiled no-match status wrapper is approximated by fmt.Errorf.
// arm64: 0x1008212a0.
func expand(path string) ([]string, error) {
	if strings.IndexAny(path, "*?[") < 0 {
		return []string{path}, nil
	}
	matches, err := filepath.Glob(path)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	if len(matches) != 0 {
		return matches, nil
	}
	if _, err := os.Lstat(path); err == nil {
		return []string{path}, nil
	}
	return nil, fmt.Errorf("%w: %s matches nothing", os.ErrNotExist, path)
}
