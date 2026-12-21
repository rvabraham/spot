package filesystem

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

var refUUID = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)

type UploadBeginReq struct {
	Ref     string `json:"ref"`
	Path    string `json:"path"`
	Roots   int    `json:"roots"`
	Entries int    `json:"entries"`
	Size    *int64 `json:"size"`
}

type DownloadBeginReq struct {
	Ref       string   `json:"ref"`
	Paths     []string `json:"paths"`
	Recursive bool     `json:"recursive"`
}

func validRef(ref, direction string) bool {
	id, ok := strings.CutPrefix(ref, direction+":")
	return ok && refUUID.MatchString(id)
}

func (b *Block) BeginDownload(ctx context.Context, cwd string, req DownloadBeginReq, ttl time.Duration) (string, DownloadTotals, error) {
	return b.downloadBeginAPI(ctx, cwd, req, ttl)
}

type downloadBeginAPI interface {
	downloadBeginAPI(context.Context, string, DownloadBeginReq, time.Duration) (string, DownloadTotals, error)
}

func (b *Block) downloadBeginAPI(ctx context.Context, cwd string, req DownloadBeginReq, ttl time.Duration) (string, DownloadTotals, error) {
	if cwd == "" {
		cwd = b.workingDir
	}
	if !validRef(req.Ref, "download") {
		return "", DownloadTotals{}, errors.New("bad_request: invalid download ref")
	}
	id, totals, err := b.DownloadPaths(ctx, cwd, req.Paths, req.Recursive, ttl)
	return id, totals, beginError(err)
}

// ? The fixture accepts one non-replacing root per upload.
func (b *Block) BeginUpload(cwd string, req UploadBeginReq, ttl time.Duration) (string, string, error) {
	return b.uploadBeginAPI(cwd, req, ttl)
}

type uploadBeginAPI interface {
	uploadBeginAPI(string, UploadBeginReq, time.Duration) (string, string, error)
}

func (b *Block) uploadBeginAPI(cwd string, req UploadBeginReq, ttl time.Duration) (string, string, error) {
	if cwd == "" {
		cwd = b.workingDir
	}
	if !validRef(req.Ref, "upload") || req.Size == nil || *req.Size < 0 || req.Roots < 1 || req.Entries < req.Roots {
		return "", "", errors.New("bad_request: invalid upload ref or totals")
	}
	if req.Roots != 1 {
		return "", "", errors.New("fixture only supports single-root upload")
	}
	input := req.Path
	if input == "" {
		input = "."
	}
	dest, err := resolvePath(input, cwd)
	if err != nil {
		return "", "", err
	}
	info, err := os.Lstat(dest)
	switch {
	case err == nil && !info.IsDir():
		return "", "", errors.New("fixture does not replace existing files")
	case os.IsNotExist(err):
		if os.IsPathSeparator(input[len(input)-1]) {
			return "", "", errors.New("upload destination must be a directory")
		}
		parent, err := os.Stat(filepath.Dir(dest))
		if err != nil {
			return "", "", err
		}
		if !parent.IsDir() {
			return "", "", errors.New("upload parent must be a directory")
		}
	case err != nil:
		return "", "", err
	}
	size := *req.Size
	id, err := b.reserveTransfer(transfer{path: dest, upload: true, size: &size, entries: req.Entries}, ttl)
	return id, dest, beginError(err)
}

// ? Fixture errors do not carry the native structured API status.
func beginError(err error) error {
	if err == nil || errors.Is(err, os.ErrClosed) {
		return err
	}
	return fmt.Errorf("begin: %w", err)
}

func closeError(err error) error {
	if err == nil || errors.Is(err, os.ErrClosed) || errors.Is(err, context.Canceled) {
		return err
	}
	return fmt.Errorf("transfer: %w", err)
}

func (b *Block) CancelReservation(id string) { b.release(id) }
