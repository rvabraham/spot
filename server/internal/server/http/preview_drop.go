package http

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"unicode"

	"github.com/rvabraham/spot/server/internal/netapi"
	"github.com/rvabraham/spot/server/internal/session"
	"github.com/rvabraham/spot/server/sdk/apitypes"
)

var previewMethodRevisions = map[string]int{
	audioCreatorName + ".status":     40,
	"server.plugin_restart":          44,
	"com.superlogical.fs.drag":       49,
	"com.superlogical.terminal.drop": 49,
	"com.superlogical.fs.drop":       52,
}

func previewRevisionError(method string, since, revision, serverRevision int) error {
	return &netapi.CodeError{Code: "revision_too_low", Err: fmt.Errorf(
		"method %q needs API revision %d, but this connection uses revision %d (the server supports 0 to %d)", method, since, revision, serverRevision)}
}

func restartPreviewPlugin(_ context.Context, in struct {
	Name string `json:"name"`
}) (any, error) {
	if in.Name == "" {
		return nil, previewError("bad_request", "name is required: use the plugin's name as server.status lists it")
	}
	return nil, previewError("plugin_not_found", "there is no block plugin named %q: server.status lists the plugins that the configuration file declares", in.Name)
}

func previewError(code apitypes.ErrorCode, message string, args ...any) error {
	return &netapi.CodeError{Code: code, Err: fmt.Errorf(message, args...)}
}

func previewBlockCall(ctx context.Context, sess *session.Session, id apitypes.BlockID, creator, name string, args json.RawMessage) (any, error) {
	scope, _ := ctx.Value(connectionKey{}).(*connectionScope)
	if scope == nil || scope.attached[sess.ID()] != sess {
		return nil, previewError("conflict", "stream is not attached to session %s", sess.ID())
	}
	if id.IsZero() {
		return nil, previewError("bad_request", "block_id is required")
	}
	block, ok := sess.Block(id)
	if !ok {
		return nil, previewError("not_found", "block %s not found", id)
	}
	if actual := block.CreatorName(); actual != creator {
		return nil, previewError("conflict", "%s.%s is for %s blocks, but block %s is a %s block", creator, name, creator, id, actual)
	}
	return callBlockMethod(ctx, sess, id, creator, name, args)
}

type blockDropPoint struct {
	X *int `json:"x"`
	Y *int `json:"y"`
}

func (p *blockDropPoint) validate() error {
	if p != nil && (p.X == nil || p.Y == nil) {
		return previewError("bad_request", "at requires x and y")
	}
	return nil
}

type blockDropItem struct {
	Kind string `json:"kind"`
	Name string `json:"name"`
	MIME string `json:"mime"`
	Size *int64 `json:"size"`
	Path string `json:"path"`
	Data []byte `json:"data"`
	Ref  string `json:"ref"`
}

type blockDropInput struct {
	At    *blockDropPoint `json:"at"`
	Items []blockDropItem `json:"items"`
}

func decodeDrop(raw json.RawMessage) (blockDropInput, error) {
	var in blockDropInput
	if err := netapi.DecodeArgs(raw, &in); err != nil {
		return in, err
	}
	if err := in.At.validate(); err != nil {
		return in, err
	}
	total := 0
	for i, item := range in.Items {
		if item.Kind == "" {
			return in, previewError("bad_request", "item %d: kind is required", i)
		}
		if name := item.Name; name != "" && (name == "." || name == ".." ||
			strings.ContainsAny(name, "/\\") || strings.ContainsFunc(name, unicode.IsControl)) {
			return in, previewError("bad_request", "item %d: the name %q is not a single file name", i, name)
		}
		if item.Size != nil && *item.Size < 0 {
			return in, previewError("bad_request", "item %d: size cannot be negative", i)
		}
		total += len(item.Data)
	}
	if total > 64<<10 {
		return in, previewError("bad_request", "drop data exceeds 64 KiB")
	}
	return in, nil
}

func (item blockDropItem) localPath() (string, os.FileInfo) {
	if !filepath.IsAbs(item.Path) || strings.ContainsFunc(item.Path, unicode.IsControl) {
		return "", nil
	}
	path := filepath.Clean(item.Path)
	info, err := os.Lstat(path)
	if err != nil || (item.Kind == "file" && !info.Mode().IsRegular()) || (item.Kind == "directory" && !info.IsDir()) {
		return "", nil
	}
	return path, info
}

func (b *terminalBlock) drop(ctx context.Context, args json.RawMessage) (any, error) {
	in, err := decodeDrop(args)
	if err != nil {
		return nil, err
	}
	paths := make([]string, 0, len(in.Items))
	var pending []pendingDrop
	for i, item := range in.Items {
		if item.Kind != "file" && item.Kind != "directory" {
			return nil, previewError("refused", "an item is not a file or folder, and a terminal only takes files and folders")
		}
		path, _ := item.localPath()
		if path == "" {
			if item.Name == "" {
				return nil, previewError("refused", "a file has no name, so the terminal can't save a copy of it")
			}
			pending = append(pending, pendingDrop{i, item})
			continue
		}
		paths = append(paths, "'"+strings.ReplaceAll(path, "'", "'\"'\"'")+"'")
	}
	if len(paths) > 0 {
		raw, err := json.Marshal(map[string]any{"parts": []map[string]string{{"paste": strings.Join(paths, " ")}}})
		if err != nil {
			return nil, err
		}
		if _, err := b.writeBatch(raw); err != nil {
			return nil, err
		}
	}
	return registerDropUploads(ctx, pending, b.receiveDrop)
}

func (b *filesystemBlock) drop(ctx context.Context, args json.RawMessage) (any, error) {
	in, err := decodeDrop(args)
	if err != nil {
		return nil, err
	}
	if len(in.Items) == 0 {
		return nil, previewError("refused", "the file browser takes only files and folders")
	}
	type copyFile struct {
		from, to string
		info     os.FileInfo
	}
	var copies []copyFile
	var pending []pendingDrop
	for i, item := range in.Items {
		if item.Kind != "file" && item.Kind != "directory" {
			return nil, previewError("refused", "the file browser takes only files and folders")
		}
		path, info := item.localPath()
		if path == "" {
			if item.Name == "" {
				return nil, previewError("refused", "cannot copy : the dropped file has no name")
			}
			pending = append(pending, pendingDrop{i, item})
			continue
		}
		name := item.Name
		if info.IsDir() {
			checkName := name
			if checkName == "" {
				checkName = filepath.Base(path)
			}
			to := filepath.Join(b.cwd, checkName)
			if rel, err := filepath.Rel(path, to); err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
				return nil, previewError("refused", "cannot copy %s into itself", checkName)
			}
		}
		if filepath.Dir(path) == filepath.Clean(b.cwd) {
			continue
		}
		if name == "" {
			return nil, previewError("refused", "cannot copy : the dropped file has no name")
		}
		if info.IsDir() {
			return nil, previewError("not_supported", "copying dropped directories is unavailable in this Spot build")
		}
		copies = append(copies, copyFile{from: path, to: filepath.Join(b.cwd, name), info: info})
	}
	for _, copy := range copies {
		if err := copyDroppedFile(copy.from, copy.to, copy.info); err != nil {
			return nil, err
		}
	}
	return registerDropUploads(ctx, pending, b.receiveDrop)
}

func copyDroppedFile(from, to string, checked os.FileInfo) error {
	in, err := os.Open(from)
	if err != nil {
		return err
	}
	defer in.Close()
	if info, err := in.Stat(); err != nil || !os.SameFile(checked, info) {
		return previewError("refused", "the source file changed before it could be copied")
	}
	out, err := os.CreateTemp(filepath.Dir(to), ".spot-drop-*")
	if err != nil {
		return err
	}
	defer os.Remove(out.Name())
	if err := out.Chmod(checked.Mode().Perm()); err != nil {
		_ = out.Close()
		return err
	}
	_, copyErr := io.Copy(out, in)
	closeErr := out.Close()
	if copyErr != nil {
		return copyErr
	}
	if closeErr != nil {
		return closeErr
	}
	return os.Link(out.Name(), to)
}
