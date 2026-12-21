package http

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"time"

	"github.com/rvabraham/spot/server/blocks/terminal"
)

type terminalUploadBatch struct {
	reserved  []bool
	paths     []string
	remaining int
	timer     *time.Timer
}

type terminalUploads struct {
	mu      sync.Mutex
	dir     string
	closed  bool
	batches map[[2]string]*terminalUploadBatch
}

func (b *terminalBlock) beginUpload(ctx context.Context, req terminal.UploadRequest, name string) (any, error) {
	scope, _ := ctx.Value(connectionKey{}).(*connectionScope)
	if scope == nil || scope.data == nil {
		return nil, errors.New("data-capable control connection required")
	}
	u := &b.uploads
	key := [2]string{scope.id, req.Batch}
	u.mu.Lock()
	if u.closed {
		u.mu.Unlock()
		return nil, errors.New("not_found: terminal closed")
	}
	if u.dir == "" {
		dir, err := os.MkdirTemp("", "spot-terminal-upload-")
		if err != nil {
			u.mu.Unlock()
			return nil, err
		}
		u.dir = dir
	}
	if u.batches == nil {
		u.batches = make(map[[2]string]*terminalUploadBatch)
	}
	batch := u.batches[key]
	if batch == nil {
		if len(u.batches) >= terminal.MaxUploadBatch {
			u.mu.Unlock()
			return nil, errors.New("conflict: too many terminal upload batches")
		}
		batch = &terminalUploadBatch{reserved: make([]bool, req.Count), paths: make([]string, req.Count), remaining: req.Count}
		u.batches[key] = batch
		batch.timer = time.AfterFunc(2*time.Minute+fileTicketTTL, func() { u.cancel(key, batch) })
	}
	if len(batch.paths) != req.Count || batch.reserved[req.Index] {
		u.mu.Unlock()
		return nil, errors.New("conflict: inconsistent terminal upload batch")
	}
	batch.reserved[req.Index] = true
	dir := u.dir
	u.mu.Unlock()

	principal := principalFor(ctx)
	var completed atomic.Bool
	cancel := func() {
		if !completed.Load() {
			u.cancel(key, batch)
		}
	}
	ticket, err := scope.data.issue(dataTicket{owner: scope.id, ref: req.Ref, ttl: fileTicketTTL, cancel: cancel, transfer: func(ctx context.Context, s *dataStream) error {
		defer cancel()
		peer := principalFor(ctx)
		if principal.UID != nil && (peer.UID == nil || *peer.UID != *principal.UID) {
			return errors.New("forbidden: upload peer differs from requesting user")
		}
		fileDir, err := os.MkdirTemp(dir, "file-")
		if err != nil {
			return err
		}
		saved := false
		defer func() {
			if !saved {
				_ = os.RemoveAll(fileDir)
			}
		}()
		filename := filepath.Join(fileDir, name)
		f, err := os.OpenFile(filename, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
		if err != nil {
			return err
		}
		if err := terminal.ReceiveUpload(f, s, *req.Size); err != nil {
			return err
		}

		u.mu.Lock()
		if u.batches[key] != batch {
			u.mu.Unlock()
			return errors.New("conflict: terminal upload batch expired")
		}
		batch.paths[req.Index] = filename
		batch.remaining--
		saved = true
		completed.Store(true)
		if batch.remaining != 0 {
			u.mu.Unlock()
			return nil
		}
		delete(u.batches, key)
		batch.timer.Stop()
		u.mu.Unlock()
		return terminal.PasteUpload(b.pty, batch.paths)
	}})
	if err != nil {
		cancel()
	}
	return fileTicketResult{ticket, fileTicketTTL.Milliseconds()}, err
}

func (u *terminalUploads) cancel(key [2]string, batch *terminalUploadBatch) {
	u.mu.Lock()
	if u.batches[key] != batch {
		u.mu.Unlock()
		return
	}
	delete(u.batches, key)
	batch.timer.Stop()
	u.mu.Unlock()
	for _, file := range batch.paths {
		if file != "" {
			_ = os.RemoveAll(filepath.Dir(file))
		}
	}
}

func (u *terminalUploads) close() {
	u.mu.Lock()
	u.closed = true
	for _, batch := range u.batches {
		batch.timer.Stop()
	}
	clear(u.batches)
	dir := u.dir
	u.mu.Unlock()
	if dir != "" {
		_ = os.RemoveAll(dir)
	}
}
