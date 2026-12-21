package dirlist

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"syscall"
)

type Request struct {
	Path   string `json:"path"`
	Prefix string `json:"prefix"`
	Limit  int    `json:"limit"`
	Files  bool   `json:"files"`
}

type Entry struct {
	Name string `json:"name"`
	Link bool   `json:"link,omitempty"`
	File bool   `json:"file,omitempty"`
}

type Response struct {
	Path      string  `json:"path"`
	Home      string  `json:"home"`
	Status    string  `json:"status"`
	Entries   []Entry `json:"entries"`
	Truncated bool    `json:"truncated"`
}

func List(ctx context.Context, path, home string, req Request, budget int) (Response, error) {
	result := Response{Path: path, Home: home, Status: "ok", Entries: []Entry{}}
	if err := ctx.Err(); err != nil {
		return result, err
	}
	info, err := os.Stat(path)
	if err != nil {
		return failedListing(result, err)
	}
	if !info.IsDir() {
		result.Status = "not_dir"
		return result, nil
	}
	f, err := os.Open(path)
	if err != nil {
		return failedListing(result, err)
	}
	defer f.Close()
	entries, err := f.ReadDir(-1)
	if err != nil {
		return failedListing(result, err)
	}
	limit := req.Limit
	if limit <= 0 {
		limit = 2000
	}
	prefix := strings.ToLower(req.Prefix)
	base, err := json.Marshal(result)
	if err != nil {
		return result, err
	}
	budget -= len(base)
	for _, entry := range entries {
		if err := ctx.Err(); err != nil {
			return result, err
		}
		if !strings.HasPrefix(strings.ToLower(entry.Name()), prefix) {
			continue
		}
		link := entry.Type()&os.ModeSymlink != 0
		dir := entry.IsDir()
		if link {
			target, err := os.Stat(filepath.Join(path, entry.Name()))
			if err != nil {
				continue
			}
			dir = target.IsDir()
		}
		if !dir && !req.Files {
			continue
		}
		cost := len(`{"name":}`) + EncodedLen(entry.Name())
		if len(result.Entries) > 0 {
			cost++
		}
		if link {
			cost += len(`,"link":true`)
		}
		if !dir {
			cost += len(`,"file":true`)
		}
		budget -= cost
		if len(result.Entries) == limit || budget < 0 {
			result.Truncated = true
			break
		}
		result.Entries = append(result.Entries, Entry{entry.Name(), link, !dir})
	}
	return result, nil
}

func failedListing(result Response, err error) (Response, error) {
	switch {
	case errors.Is(err, syscall.ENOTDIR):
		result.Status = "not_dir"
	case errors.Is(err, os.ErrNotExist):
		result.Status = "missing"
	case errors.Is(err, os.ErrPermission):
		result.Status = "denied"
	default:
		return result, err
	}
	return result, nil
}

func Resolve(name, cwd, home string) string {
	if filepath.IsAbs(name) {
		return filepath.Clean(name)
	}
	if home != "" && (name == "~" || strings.HasPrefix(name, "~/")) {
		return filepath.Join(home, strings.TrimPrefix(strings.TrimPrefix(name, "~"), "/"))
	}
	return filepath.Join(cwd, name)
}

func EncodedLen(name string) int {
	b, _ := json.Marshal(name)
	return len(b)
}
