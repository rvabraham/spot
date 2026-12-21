package http

import (
	"archive/tar"
	"context"
	"crypto/rand"
	"encoding/base32"
	"encoding/json"
	"errors"
	"io"
	"mime"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/rvabraham/spot/server/internal/session"
	"github.com/rvabraham/spot/server/internal/treecopy"
	"github.com/rvabraham/spot/server/sdk/apitypes"
)

const maxDropRefs = 128

type dropTargetKey struct{}

type dropTarget struct {
	session *session.Session
	block   apitypes.BlockID
}

type dropDataRef struct {
	session  apitypes.SessionID
	block    apitypes.BlockID
	expires  time.Time
	transfer func(context.Context, *dataStream) error
}

type pendingDrop struct {
	index int
	item  blockDropItem
}

type dropSend struct {
	Item int    `json:"item"`
	Ref  string `json:"ref"`
}

type dropResult struct {
	Send []dropSend `json:"send,omitempty"`
}

func dropRefID(prefix string) (string, error) {
	var id [16]byte
	if _, err := rand.Read(id[:]); err != nil {
		return "", err
	}
	return prefix + ":" + base32.StdEncoding.WithPadding(base32.NoPadding).EncodeToString(id[:]), nil
}

func dropScope(ctx context.Context) (*connectionScope, dropTarget, bool) {
	scope, _ := ctx.Value(connectionKey{}).(*connectionScope)
	target, ok := ctx.Value(dropTargetKey{}).(dropTarget)
	return scope, target, ok && scope != nil && scope.data != nil
}

func (scope *connectionScope) reserveDrop(target dropTarget, ref string, transfer func(context.Context, *dataStream) error) error {
	now := time.Now()
	for id, entry := range scope.dropRefs {
		if !now.Before(entry.expires) {
			delete(scope.dropRefs, id)
		}
	}
	if len(scope.dropRefs) >= maxDropRefs {
		return previewError("conflict", "too many pending drop transfers")
	}
	if scope.dropRefs == nil {
		scope.dropRefs = make(map[string]dropDataRef)
	}
	scope.dropRefs[ref] = dropDataRef{target.session.ID(), target.block, now.Add(fileTicketTTL), transfer}
	return nil
}

func (scope *connectionScope) issueDropData(entry dropDataRef) (fileTicketResult, error) {
	ttl := time.Until(entry.expires)
	sess := scope.attached[entry.session]
	if ttl <= 0 || sess == nil {
		return fileTicketResult{}, previewError("not_found", "no pending drop transfer")
	}
	if _, ok := sess.Block(entry.block); !ok {
		return fileTicketResult{}, session.ErrBlockNotFound
	}
	ticket, err := scope.data.issue(dataTicket{owner: scope.id, ttl: ttl, transfer: func(ctx context.Context, stream *dataStream) error {
		if _, ok := sess.Block(entry.block); !ok {
			return session.ErrBlockNotFound
		}
		return entry.transfer(ctx, stream)
	}})
	return fileTicketResult{ticket, ttl.Milliseconds()}, err
}

func (b *remoteTerminal) callDrop(ctx context.Context, method string, input any) (any, error) {
	scope, target, ok := dropScope(ctx)
	if !ok {
		return nil, previewError("conflict", "data-capable control connection required")
	}
	client, err := OpenUnixControl(ctx, b.socket)
	if err != nil {
		return nil, err
	}
	defer func() {
		if client != nil {
			_ = client.Close()
		}
	}()
	if err := remoteCall(ctx, client, "session.attach", b.target.sessionTarget, nil); err != nil {
		return nil, err
	}
	var raw json.RawMessage
	if err := remoteCall(ctx, client, "block.method", input, &raw); err != nil {
		return nil, err
	}
	var refs struct {
		dropResult
		dragResult
	}
	if err := json.Unmarshal(raw, &refs); err != nil {
		return nil, err
	}
	if len(refs.Send)+len(refs.Items) == 0 {
		return raw, nil
	}
	conn := client
	var finish func()
	var reserved []string
	reserve := func(ref string) error {
		var ticket fileTicketResult
		if err := remoteCall(ctx, conn, "data.connect", struct {
			blockTarget
			Ref      string `json:"data_ref_id"`
			Protocol string `json:"subprotocol"`
		}{b.target, ref, BytesProtocol}, &ticket); err != nil {
			return err
		}
		if err := scope.reserveDrop(target, ref, func(ctx context.Context, stream *dataStream) error {
			defer finish()
			remote, err := OpenUnixBytes(ctx, b.socket, ticket.Ticket)
			if err != nil {
				return err
			}
			defer remote.Close()
			if method == "drop" {
				if _, err := io.Copy(remote, stream); err != nil {
					return err
				}
				if err := remote.CloseWrite(); err != nil {
					return err
				}
			}
			_, err = io.Copy(stream, remote)
			return err
		}); err != nil {
			return err
		}
		reserved = append(reserved, ref)
		return nil
	}
	defer func() {
		if client != nil {
			for _, ref := range reserved {
				delete(scope.dropRefs, ref)
			}
		}
	}()
	for _, item := range refs.Send {
		if err := reserve(item.Ref); err != nil {
			return nil, err
		}
	}
	for _, item := range refs.Items {
		if item.Ref == "" {
			continue
		}
		if err := reserve(item.Ref); err != nil {
			return nil, err
		}
	}
	var mu sync.Mutex
	remaining := len(reserved)
	stop := context.AfterFunc(scope.ctx, func() { _ = conn.Close() })
	timer := time.AfterFunc(fileTicketTTL, func() {
		stop()
		_ = conn.Close()
	})
	finish = func() {
		mu.Lock()
		defer mu.Unlock()
		remaining--
		if remaining == 0 {
			timer.Stop()
			stop()
			_ = conn.Close()
		}
	}
	client = nil
	return raw, nil
}

func registerDropUploads(ctx context.Context, pending []pendingDrop, receive func(context.Context, blockDropItem, io.Reader) error) (any, error) {
	var result dropResult
	if len(pending) == 0 {
		return result, nil
	}
	scope, target, ok := dropScope(ctx)
	if !ok {
		return nil, previewError("conflict", "data-capable control connection required")
	}
	for _, upload := range pending {
		ref, err := dropRefID("drop")
		if err == nil {
			err = scope.reserveDrop(target, ref, func(ctx context.Context, stream *dataStream) error {
				return receive(ctx, upload.item, stream)
			})
		}
		if err != nil {
			for _, item := range result.Send {
				delete(scope.dropRefs, item.Ref)
			}
			return nil, err
		}
		result.Send = append(result.Send, dropSend{upload.index, ref})
	}
	return result, nil
}

type dragResult struct {
	Items []dragItem `json:"items,omitempty"`
}

type dragItem struct {
	Kind string `json:"kind"`
	Name string `json:"name"`
	MIME string `json:"mime,omitempty"`
	Size *int64 `json:"size,omitempty"`
	Path string `json:"path"`
	Ref  string `json:"ref"`
}

func (b *filesystemBlock) drag(ctx context.Context, at *blockDropPoint) (any, error) {
	if err := at.validate(); err != nil {
		return nil, err
	}
	empty := dragResult{}
	scope, target, ok := dropScope(ctx)
	if !ok || at == nil || *at.X < 0 || *at.Y < 1 {
		return empty, nil
	}
	block, ok := target.session.Block(target.block)
	if !ok || block.Window() == nil || block.Flavor() != "com.superlogical.fs.browser" {
		return empty, nil
	}
	entries, err := os.ReadDir(b.cwd)
	if err != nil {
		return nil, err
	}
	entries = slices.DeleteFunc(entries, func(ent os.DirEntry) bool { return strings.HasPrefix(ent.Name(), ".") })
	slices.SortStableFunc(entries, func(a, b os.DirEntry) int {
		if a.IsDir() != b.IsDir() {
			if a.IsDir() {
				return -1
			}
			return 1
		}
		return strings.Compare(strings.ToLower(a.Name()), strings.ToLower(b.Name()))
	})
	row := *at.Y - 1
	if row >= len(entries) {
		return empty, nil
	}
	entry := entries[row]
	info, err := entry.Info()
	if err != nil {
		return nil, err
	}
	item := dragItem{Kind: "directory", Name: info.Name(), Path: filepath.Join(b.cwd, info.Name())}
	if !info.IsDir() {
		if !info.Mode().IsRegular() {
			return empty, nil
		}
		item.Kind = "file"
		item.MIME, _, _ = strings.Cut(mime.TypeByExtension(filepath.Ext(item.Name)), ";")
		size := info.Size()
		item.Size = &size
	}
	item.Ref, err = dropRefID("drag")
	if err != nil {
		return nil, err
	}
	err = scope.reserveDrop(target, item.Ref, func(ctx context.Context, stream *dataStream) error {
		current, err := os.Lstat(item.Path)
		if err != nil || !os.SameFile(info, current) {
			return previewError("refused", "the dragged item changed before it could be read")
		}
		plan, err := treecopy.NewPlan(ctx, item.Path, item.Name, true)
		if err != nil {
			return err
		}
		return treecopy.Pack(ctx, plan, stream)
	})
	return dragResult{[]dragItem{item}}, err
}

func receiveDropTar(ctx context.Context, item blockDropItem, dst string, src io.Reader) error {
	if _, err := os.Lstat(dst); !os.IsNotExist(err) {
		if err != nil {
			return err
		}
		return os.ErrExist
	}
	tr := tar.NewReader(src)
	header, err := tr.Next()
	if err != nil {
		return err
	}
	if item.Kind == "directory" {
		return treecopy.Extract(ctx, tr, dropTarPadding{src}, header, dst, nil)
	}
	if header.Typeflag != tar.TypeReg || (item.Size != nil && *item.Size != header.Size) {
		return errors.New("dropped file does not match its declared type or size")
	}
	file, err := os.CreateTemp(filepath.Dir(dst), ".spot-drop-*")
	if err != nil {
		return err
	}
	defer os.Remove(file.Name())
	defer file.Close()
	if _, err := io.Copy(file, tr); err != nil {
		return err
	}
	if _, err := tr.Next(); err != io.EOF {
		return errors.New("expected one dropped file")
	}
	if _, err := (dropTarPadding{src}).Read(nil); err != io.EOF {
		return err
	}
	if err := file.Chmod(os.FileMode(header.Mode).Perm()); err != nil {
		return err
	}
	if err := file.Close(); err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	return os.Link(file.Name(), dst)
}

type dropTarPadding struct{ io.Reader }

func (r dropTarPadding) Read(_ []byte) (int, error) {
	var buf [4096]byte
	for {
		n, err := r.Reader.Read(buf[:])
		for _, b := range buf[:n] {
			if b != 0 {
				return 0, errors.New("unexpected data after dropped item")
			}
		}
		if err != nil {
			return 0, err
		}
	}
}

func (b *filesystemBlock) receiveDrop(ctx context.Context, item blockDropItem, src io.Reader) error {
	return receiveDropTar(ctx, item, filepath.Join(b.cwd, item.Name), src)
}

func (b *terminalBlock) receiveDrop(ctx context.Context, item blockDropItem, src io.Reader) error {
	u := &b.uploads
	u.mu.Lock()
	if u.closed {
		u.mu.Unlock()
		return os.ErrClosed
	}
	if u.dir == "" {
		dir, err := os.MkdirTemp("", "spot-terminal-upload-")
		if err != nil {
			u.mu.Unlock()
			return err
		}
		u.dir = dir
	}
	dir, err := os.MkdirTemp(u.dir, "file-")
	u.mu.Unlock()
	if err != nil {
		return err
	}
	path := filepath.Join(dir, item.Name)
	if err := receiveDropTar(ctx, item, path, src); err != nil {
		_ = os.RemoveAll(dir)
		return err
	}
	if strings.ContainsFunc(path, func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsDigit(r) && !strings.ContainsRune("/._-", r)
	}) {
		path = "'" + strings.ReplaceAll(path, "'", "'\"'\"'") + "'"
	}
	args, err := json.Marshal(map[string]any{"parts": []map[string]string{{"paste": path + " "}}})
	if err != nil {
		return err
	}
	_, err = b.writeBatch(args)
	return err
}
