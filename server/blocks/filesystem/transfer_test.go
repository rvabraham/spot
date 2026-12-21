package filesystem

import (
	"archive/tar"
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestCreatorJournalLifecycle(t *testing.T) {
	root := t.TempDir()
	journalDir := filepath.Join(root, "journal")
	block, err := (Creator{JournalDir: journalDir}).Create(Options{WorkingDir: root})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = block.Close() })
	if block.workingDir != root || block.API() != block || block.Snapshot(context.Background(), io.Discard) != nil {
		t.Fatal("incorrect filesystem creator state")
	}
	entry := ".spot-upload-test"
	if err := block.journal.add(entry); err != nil {
		t.Fatal(err)
	}
	if err := CleanStale(journalDir, time.Now().Add(time.Second)); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(journalDir, entry)); !os.IsNotExist(err) {
		t.Fatalf("stale marker retained: %v", err)
	}
}

func TestCloseClearsPendingTransfers(t *testing.T) {
	var block Block
	id, err := block.DownloadBegin("file", time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	if err := block.Close(); err != nil {
		t.Fatal(err)
	}
	if err := block.Send(context.Background(), id, io.Discard); err == nil {
		t.Fatal("closed block accepted ticket")
	}
	if _, err := block.UploadBegin("file", time.Minute); !errors.Is(err, os.ErrClosed) {
		t.Fatal(err)
	}
}

func TestCloseCancelsClaimedTransfer(t *testing.T) {
	var b Block
	id, err := b.DownloadBegin("file", time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	started := make(chan struct{})
	done := make(chan error, 1)
	go func() {
		done <- b.runTransfer(context.Background(), id, false, func(ctx context.Context, _ transfer) error {
			close(started)
			<-ctx.Done()
			return ctx.Err()
		})
	}()
	select {
	case <-started:
	case <-time.After(time.Second):
		t.Fatal("transfer did not start")
	}
	if err := b.Close(); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Fatal(err)
		}
	case <-time.After(time.Second):
		t.Fatal("transfer was not canceled")
	}
}

func TestUploadDownload(t *testing.T) {
	var block Block
	var wire bytes.Buffer
	tw := tar.NewWriter(&wire)
	if err := tw.WriteHeader(&tar.Header{Name: "file", Size: 3, Mode: 0600}); err != nil {
		t.Fatal(err)
	}
	if _, err := io.WriteString(tw, "rex"); err != nil {
		t.Fatal(err)
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "file")
	upload, err := block.UploadBegin(path, time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	if err := block.Receive(ctx, upload, bytes.NewReader(wire.Bytes()), 3); err != nil {
		t.Fatal(err)
	}
	if err := block.Receive(ctx, upload, bytes.NewReader(wire.Bytes()), 3); err == nil {
		t.Fatal("reused reservation")
	}
	download, err := block.DownloadBegin(path, time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	wire.Reset()
	if err := block.Send(ctx, download, &wire); err != nil {
		t.Fatal(err)
	}
	tr := tar.NewReader(&wire)
	if _, err := tr.Next(); err != nil {
		t.Fatal(err)
	}
	data, err := io.ReadAll(tr)
	if err != nil || string(data) != "rex" {
		t.Fatalf("%q %v", data, err)
	}
}

func TestDownloadPathsRecursive(t *testing.T) {
	dir := t.TempDir()
	tree := filepath.Join(dir, "tree")
	if err := os.Mkdir(tree, 0700); err != nil {
		t.Fatal(err)
	}
	for name, body := range map[string]string{"tree/a": "abc", "extra.txt": "d"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0600); err != nil {
			t.Fatal(err)
		}
	}
	ctx := context.Background()
	var b Block
	defer b.Close()
	if _, _, err := b.DownloadPaths(ctx, dir, []string{"tree"}, false, time.Minute); err == nil {
		t.Fatal("nonrecursive directory accepted")
	}
	id, totals, err := b.DownloadPaths(ctx, dir, []string{"tree", "*.txt"}, true, time.Minute)
	if err != nil || totals != (DownloadTotals{Roots: 2, Entries: 3, Size: 4}) {
		t.Fatal(totals, err)
	}
	var wire bytes.Buffer
	if err := b.Send(ctx, id, &wire); err != nil {
		t.Fatal(err)
	}
	tr := tar.NewReader(&wire)
	for _, entry := range []struct{ name, data string }{{"tree/", ""}, {"tree/a", "abc"}, {"extra.txt", "d"}} {
		h, err := tr.Next()
		if err != nil || h.Name != entry.name {
			t.Fatal(h, err)
		}
		data, err := io.ReadAll(tr)
		if err != nil || string(data) != entry.data {
			t.Fatal(string(data), err)
		}
	}
	if _, err := tr.Next(); !errors.Is(err, io.EOF) {
		t.Fatal(err)
	}
}
