package filesystem

import (
	"archive/tar"
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"io"
	"os"
	"os/user"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/rvabraham/spot/server/internal/treecopy"
)

type transfer struct {
	client   string
	path     string
	plan     *treecopy.Plan
	size     *int64
	entries  int
	upload   bool
	expiry   *time.Timer
	deadline time.Time
}

type Block struct {
	workingDir    string
	journal       *journal
	mu            sync.Mutex
	pending       map[string]transfer
	closed        bool
	activeContext context.Context
	cancelActive  context.CancelFunc
}

func (b *Block) Close() error {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.closed = true
	b.releaseWaiting(func(string, transfer) bool { return true })
	if b.cancelActive != nil {
		b.cancelActive()
	}
	return nil
}

func (b *Block) releaseWaiting(match func(string, transfer) bool) {
	for id, item := range b.pending {
		if match(id, item) {
			b.cleanUp(item)
			delete(b.pending, id)
		}
	}
}

func (b *Block) cleanUp(item transfer) { item.expiry.Stop() }

func (b *Block) checkBegin() error {
	if b.closed {
		return os.ErrClosed
	}
	return nil
}

func (b *Block) checkRoom() error {
	// ? Clean per-block reservation bound.
	if len(b.pending) >= 32 {
		return errors.New("too many pending transfers")
	}
	return nil
}

func resolvePath(path, cwd string) (string, error) {
	if path == "" {
		return "", errors.New("path is required")
	}
	if path == "~" || strings.HasPrefix(path, "~/") {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", err
		}
		return filepath.Join(home, strings.TrimPrefix(strings.TrimPrefix(path, "~"), "/")), nil
	}
	if strings.HasPrefix(path, "~") {
		name, rest, _ := strings.Cut(path[1:], "/")
		account, err := user.Lookup(name)
		if err != nil {
			return "", err
		}
		return filepath.Join(account.HomeDir, rest), nil
	}
	if filepath.IsAbs(path) {
		return filepath.Clean(path), nil
	}
	return filepath.Abs(filepath.Join(cwd, path))
}

func (b *Block) UploadBegin(path string, ttl time.Duration) (string, error) {
	return b.reserve(path, true, ttl)
}
func (b *Block) DownloadBegin(path string, ttl time.Duration) (string, error) {
	return b.reserve(path, false, ttl)
}

func (b *Block) reserve(path string, upload bool, ttl time.Duration) (string, error) {
	if ttl <= 0 || path == "" {
		return "", errors.New("path and positive expiry required")
	}
	path, err := resolvePath(path, "")
	if err != nil {
		return "", err
	}
	return b.reserveTransfer(transfer{path: path, upload: upload}, ttl)
}

func (b *Block) reserveTransfer(item transfer, ttl time.Duration) (string, error) {
	if ttl <= 0 {
		return "", errors.New("positive expiry required")
	}
	var random [16]byte
	if _, err := rand.Read(random[:]); err != nil {
		return "", err
	}
	id := hex.EncodeToString(random[:])
	b.mu.Lock()
	defer b.mu.Unlock()
	if err := b.checkBegin(); err != nil {
		return "", err
	}
	if err := b.checkRoom(); err != nil {
		return "", err
	}
	if b.pending == nil {
		b.pending = make(map[string]transfer)
	}
	item.deadline = time.Now().Add(ttl)
	item.expiry = time.AfterFunc(ttl, func() {
		b.mu.Lock()
		defer b.mu.Unlock()
		b.releaseWaiting(func(waiting string, _ transfer) bool { return waiting == id })
	})
	b.pending[id] = item
	return id, nil
}

func (b *Block) release(id string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if item, ok := b.pending[id]; ok {
		b.cleanUp(item)
		delete(b.pending, id)
	}
}

func (b *Block) claim(id string, upload bool) (transfer, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	item, ok := b.pending[id]
	if !ok || item.upload != upload {
		return transfer{}, errors.New("invalid transfer reservation")
	}
	b.cleanUp(item)
	delete(b.pending, id)
	if !time.Now().Before(item.deadline) {
		return transfer{}, errors.New("transfer reservation expired")
	}
	return item, nil
}

type contextReader struct {
	ctx context.Context
	r   io.Reader
}

func (r contextReader) Read(data []byte) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	return r.r.Read(data)
}

func (b *Block) runTransfer(ctx context.Context, id string, upload bool, run func(context.Context, transfer) error) error {
	item, err := b.claim(id, upload)
	if err != nil {
		return err
	}
	b.mu.Lock()
	if b.closed {
		b.mu.Unlock()
		return os.ErrClosed
	}
	if b.activeContext == nil {
		b.activeContext, b.cancelActive = context.WithCancel(context.Background())
	}
	blockContext := b.activeContext
	b.mu.Unlock()
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	stop := context.AfterFunc(blockContext, cancel)
	defer stop()
	if blockContext.Err() != nil {
		return os.ErrClosed
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	return closeError(run(ctx, item))
}

// ? Fixture transfers take a previously issued ID rather than a native SDK handle.
func (b *Block) Data(ctx context.Context, id string, upload bool, stream io.ReadWriter, maxBytes int64) error {
	if upload {
		return b.Receive(ctx, id, stream, maxBytes)
	}
	return b.Send(ctx, id, stream)
}

func (b *Block) Receive(ctx context.Context, id string, src io.Reader, maxBytes int64) error {
	return b.runTransfer(ctx, id, true, func(ctx context.Context, item transfer) error {
		return b.receive(ctx, item, src, maxBytes)
	})
}

func (b *Block) receive(ctx context.Context, item transfer, src io.Reader, maxBytes int64) error {
	tr := tar.NewReader(contextReader{ctx, src})
	h, err := tr.Next()
	if err != nil {
		return err
	}
	if item.size != nil && h.Typeflag == tar.TypeDir {
		if *item.size > maxBytes {
			return errors.New("upload size exceeds limit")
		}
		return ReceiveTree(ctx, tr, contextReader{ctx, src}, h, item.path, &DownloadTotals{Roots: 1, Entries: item.entries, Size: *item.size})
	}
	if h.Typeflag != tar.TypeReg || h.Size < 0 || h.Size > maxBytes || !filepath.IsLocal(h.Name) || filepath.Base(h.Name) != h.Name {
		return errors.New("invalid upload entry")
	}
	if item.size != nil && (h.Size != *item.size || item.entries != 1) {
		return errors.New("upload totals do not match reservation")
	}
	target := item.path
	if info, err := os.Lstat(target); err == nil && info.IsDir() {
		target = filepath.Join(target, h.Name)
	}
	stage, err := os.CreateTemp(filepath.Dir(target), ".spot-upload-*")
	if err != nil {
		return err
	}
	defer os.Remove(stage.Name())
	defer stage.Close()
	if err := b.journal.add(stage.Name()); err != nil {
		return err
	}
	defer b.journal.remove(stage.Name())
	if _, err = io.Copy(stage, tr); err != nil {
		return err
	}
	if _, err = tr.Next(); err != io.EOF {
		return errors.New("expected exactly one upload entry")
	}
	if item.size != nil {
		var trailing [1]byte
		if _, err = io.ReadFull(contextReader{ctx, src}, trailing[:]); err != io.EOF {
			return errors.New("expected upload stream end after tar")
		}
	}
	if err = stage.Close(); err != nil {
		return err
	}
	if err = ctx.Err(); err != nil {
		return err
	}
	return os.Link(stage.Name(), target)
}

func (b *Block) Send(ctx context.Context, id string, dst io.Writer) error {
	return b.runTransfer(ctx, id, false, func(ctx context.Context, item transfer) error {
		return b.send(ctx, item, dst)
	})
}

func (b *Block) send(ctx context.Context, item transfer, dst io.Writer) error {
	if item.plan != nil {
		return treecopy.Pack(ctx, item.plan, dst)
	}
	info, err := os.Lstat(item.path)
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() {
		return errors.New("download requires a regular file")
	}
	file, err := os.Open(item.path)
	if err != nil {
		return err
	}
	defer file.Close()
	opened, err := file.Stat()
	if err != nil {
		return err
	}
	if !os.SameFile(info, opened) {
		return errors.New("download source changed")
	}
	h, err := tar.FileInfoHeader(opened, "")
	if err != nil {
		return err
	}
	tw := tar.NewWriter(dst)
	if err = tw.WriteHeader(h); err != nil {
		return err
	}
	if _, err = io.CopyN(tw, contextReader{ctx, file}, h.Size); err != nil {
		return err
	}
	return tw.Close()
}
