package cgroup

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

func OpenDelegated(root string) (*Manager, error) {
	if root != "1" {
		return Open(root)
	}
	data, err := os.ReadFile("/proc/self/cgroup")
	if err != nil {
		return nil, err
	}
	root, leaf, err := delegatedPaths("/sys/fs/cgroup", string(data))
	if err != nil {
		return nil, err
	}
	if err := os.Mkdir(leaf, 0755); err != nil && !errors.Is(err, os.ErrExist) {
		return nil, fmt.Errorf("create server cgroup: %w", err)
	}
	if err := os.WriteFile(filepath.Join(leaf, "cgroup.procs"), []byte(strconv.Itoa(os.Getpid())), 0644); err != nil {
		return nil, fmt.Errorf("join server cgroup: %w", err)
	}
	controllers, err := os.ReadFile(filepath.Join(root, "cgroup.controllers"))
	if err != nil {
		return nil, err
	}
	var enable []string
	for _, controller := range strings.Fields(string(controllers)) {
		enable = append(enable, "+"+controller)
	}
	if len(enable) != 0 {
		if err := os.WriteFile(filepath.Join(root, "cgroup.subtree_control"), []byte(strings.Join(enable, " ")), 0644); err != nil {
			return nil, fmt.Errorf("enable delegated cgroup controllers: %w", err)
		}
	}
	return Open(root)
}

func delegatedPaths(mount, self string) (root, leaf string, err error) {
	for _, line := range strings.Split(self, "\n") {
		path, ok := strings.CutPrefix(line, "0::")
		if !ok || !filepath.IsAbs(path) || path == "/" || filepath.Clean(path) != path {
			continue
		}
		dir := filepath.Join(mount, path)
		if filepath.Base(dir) == "server" {
			if filepath.Dir(dir) == mount {
				break
			}
			return filepath.Dir(dir), dir, nil
		}
		return dir, filepath.Join(dir, "server"), nil
	}
	return "", "", errors.New("no delegated cgroup v2 path found")
}
