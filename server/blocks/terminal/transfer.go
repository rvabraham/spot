package terminal

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path"
	"regexp"
	"strconv"
	"strings"
	"unicode"

	"github.com/rvabraham/spot/server/internal/netapi"
)

const maxTransferSize = 256 << 20
const MaxUploadBatch = 64

var transferRef = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)

func validTransferRef(ref, prefix string) bool {
	id, ok := strings.CutPrefix(ref, prefix)
	return ok && transferRef.MatchString(id)
}

type UploadRequest struct {
	Ref   string `json:"ref"`
	Name  string `json:"name"`
	Size  *int64 `json:"size"`
	Batch string `json:"batch"`
	Index int    `json:"index"`
	Count int    `json:"count"`
}

func UploadBeginAPI(ctx context.Context, args json.RawMessage, begin func(context.Context, UploadRequest, string) (any, error)) (any, error) {
	var req UploadRequest
	if err := netapi.DecodeArgs(args, &req); err != nil {
		return nil, err
	}
	name, err := req.Prepare()
	if err != nil {
		return nil, err
	}
	return begin(ctx, req, name)
}

type DownloadRequest struct {
	Ref         string `json:"ref"`
	Path        string `json:"path"`
	IfNoneMatch string `json:"if_none_match"`
}

func DownloadBeginAPI(ctx context.Context, args json.RawMessage, begin func(context.Context, DownloadRequest) (any, error)) (any, error) {
	var req DownloadRequest
	if err := netapi.DecodeArgs(args, &req); err != nil {
		return nil, err
	}
	if err := ValidateDownload(req.Ref, req.Path); err != nil {
		return nil, err
	}
	return begin(ctx, req)
}

func (r *UploadRequest) Prepare() (string, error) {
	name := strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return -1
		}
		return r
	}, path.Base(strings.ReplaceAll(r.Name, "\\", "/")))
	if !validTransferRef(r.Ref, "upload:") || name == "." || name == ".." || name == "/" || name == "" ||
		r.Size == nil || *r.Size < 0 || *r.Size > maxTransferSize {
		return "", errors.New("bad_request: invalid upload ref, filename, or size")
	}
	if r.Batch == "" {
		r.Batch, r.Count, r.Index = r.Ref, 1, 0
	}
	if len(r.Batch) > 128 || r.Count < 1 || r.Count > MaxUploadBatch || r.Index < 0 || r.Index >= r.Count {
		return "", errors.New("bad_request: invalid upload batch")
	}
	return name, nil
}

func ValidateDownload(ref, path string) error {
	if !validTransferRef(ref, "download:") || path == "" {
		return errors.New("bad_request: invalid download ref or path")
	}
	return nil
}

func DownloadMetadata(path string, info os.FileInfo, ifNoneMatch string) (map[string]any, bool, error) {
	if !info.Mode().IsRegular() {
		return nil, false, errors.New("bad_request: download requires a regular file")
	}
	if info.Size() > maxTransferSize {
		return nil, false, errors.New("bad_request: terminal download exceeds the fixture size limit")
	}
	version := strconv.FormatInt(info.ModTime().UnixNano(), 36) + "-" + strconv.FormatInt(info.Size(), 36)
	out := map[string]any{"path": path, "name": info.Name(), "size": info.Size(), "modified_at": info.ModTime().UTC(), "version": version}
	if ifNoneMatch == version {
		out["not_modified"] = true
		return out, true, nil
	}
	return out, false, nil
}

func ReceiveUpload(dst io.WriteCloser, src io.Reader, size int64) error {
	n, err := io.Copy(dst, io.LimitReader(src, size+1))
	if err = errors.Join(err, dst.Close()); err != nil {
		return err
	}
	if n != size {
		return errors.New("bad_request: upload did not match declared size")
	}
	return nil
}

func PasteUpload(dst io.Writer, paths []string) error {
	quoted := make([]string, len(paths))
	for i, file := range paths {
		quoted[i] = "'" + strings.ReplaceAll(file, "'", "'\\''") + "'"
	}
	_, err := io.WriteString(dst, strings.Join(quoted, " "))
	return err
}

func SendDownload(dst io.Writer, path string, info os.FileInfo) error {
	file, err := os.Open(path)
	if err != nil {
		return err
	}
	defer file.Close()
	current, err := file.Stat()
	if err != nil {
		return err
	}
	if !os.SameFile(info, current) || current.Size() != info.Size() || !current.ModTime().Equal(info.ModTime()) {
		return errors.New("conflict: download file changed")
	}
	_, err = io.CopyN(dst, file, info.Size())
	return err
}
