package cli

import (
	"archive/tar"
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/rvabraham/spot/server/blocks/filesystem"
	control "github.com/rvabraham/spot/server/internal/server/http"
	"github.com/spf13/cobra"
)

func (t *endpoint) newCpCommand() *cobra.Command {
	var session string
	var recursive, progress bool
	cmd := &cobra.Command{Use: "cp SOURCE DEST", Args: cobra.ExactArgs(2), RunE: func(cmd *cobra.Command, args []string) error {
		var report *cpProgress
		if progress {
			// ? The fixture writes individual progress lines even on a terminal.
			report = &cpProgress{w: cmd.ErrOrStderr(), interval: 100 * time.Millisecond}
		}
		return t.cp(cmd, session, args[0], args[1], recursive, report)
	}}
	cmd.Flags().StringVarP(&session, "session", "s", "", "use session SESSION")
	cmd.Flags().BoolVarP(&recursive, "recursive", "r", false, "copy directories where supported")
	cmd.Flags().BoolVar(&progress, "progress", false, "show copy progress on standard error")
	return cmd
}

// ? Fixture copy is non-replacing and uses an explicit server URL.
func (t *endpoint) cp(cmd *cobra.Command, selector, src, dst string, recursive bool, progress *cpProgress) (err error) {
	sources, destination, err := parseCpOperands([]string{src, dst}, func(string) bool { return false })
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(cmd.Context(), t.timeout)
	defer cancel()
	client, openData, err := t.openCopyTransport(ctx)
	if err != nil {
		return err
	}
	defer func() { err = cpCloseError(err, client.Close()) }()
	transfer := &cpTransfer{client: client, openData: openData, report: progress}
	sessionID, err := t.cpSession(ctx, cmd, transfer, selector)
	if err != nil {
		return err
	}
	if selector == "" {
		defer func() {
			cleanup, stop := context.WithTimeout(context.WithoutCancel(ctx), t.timeout)
			defer stop()
			_ = transfer.call(cleanup, "session.destroy", map[string]string{"session_id": sessionID}, nil)
		}()
	}
	if err := transfer.call(ctx, "session.attach", map[string]string{"session_id": sessionID}, nil); err != nil {
		return err
	}
	var block struct {
		ID string `json:"block_id"`
	}
	if err := transfer.call(ctx, "session.new_block", map[string]string{"session_id": sessionID, "flavor": "com.superlogical.fs.fs"}, &block); err != nil {
		return err
	}
	transfer.session, transfer.block = sessionID, block.ID
	defer func() {
		cleanup, stop := context.WithTimeout(context.WithoutCancel(ctx), t.timeout)
		defer stop()
		_ = transfer.call(cleanup, "block.close", map[string]string{"session_id": sessionID, "block_id": block.ID}, nil)
	}()
	defer func() { progress.done(err == nil) }()
	if destination.remote {
		return transfer.upload(ctx, src, destination.path, recursive)
	}
	return transfer.download(ctx, sources[0].path, dst, recursive)
}

type cpTransfer struct {
	client         *control.ControlClient
	openData       func(context.Context, string) (*control.BytesClient, error)
	session, block string
	report         *cpProgress
}

func (t *endpoint) cpSession(ctx context.Context, cmd *cobra.Command, transfer *cpTransfer, selector string) (string, error) {
	if selector != "" {
		ids, err := t.listSessionIDs(cmd, selector, false)
		if err != nil {
			return "", err
		}
		return ids[0], nil
	}
	var created struct {
		ID string `json:"session_id"`
	}
	err := transfer.call(ctx, "session.create", struct{}{}, &created)
	return created.ID, err
}

func (t *cpTransfer) call(ctx context.Context, method string, args any, out any) error {
	payload, err := json.Marshal(args)
	if err != nil {
		return err
	}
	raw, err := t.client.Call(ctx, method, payload)
	if err != nil {
		return err
	}
	if out != nil {
		return json.Unmarshal(raw, out)
	}
	return nil
}

func (t *cpTransfer) begin(ctx context.Context) openCopy {
	return func(direction string, args map[string]any) (*control.BytesClient, error) {
		var raw [16]byte
		if _, err := rand.Read(raw[:]); err != nil {
			return nil, err
		}
		raw[6] = raw[6]&0xf | 0x40
		raw[8] = raw[8]&0x3f | 0x80
		args["ref"] = fmt.Sprintf("%s:%x-%x-%x-%x-%x", direction, raw[:4], raw[4:6], raw[6:8], raw[8:10], raw[10:])
		var result struct {
			Ticket  string `json:"ticket"`
			Roots   int    `json:"roots"`
			Entries int    `json:"entries"`
			Size    int64  `json:"size"`
		}
		if err := t.call(ctx, "com.superlogical.fs."+direction+"_begin", map[string]any{"session_id": t.session, "block_id": t.block, "args": args}, &result); err != nil {
			return nil, err
		}
		if direction == "download" {
			t.progress(filesystem.DownloadTotals{Roots: result.Roots, Entries: result.Entries, Size: result.Size})
		}
		return t.openData(ctx, result.Ticket)
	}
}

func (t *cpTransfer) progress(totals filesystem.DownloadTotals) {
	if t.report != nil {
		t.report.totals = totals
	}
}

func (t *cpTransfer) upload(ctx context.Context, src, dst string, recursive bool) error {
	begin := t.begin(ctx)
	if recursive {
		if info, err := os.Stat(src); err == nil && info.IsDir() {
			return uploadDirectory(ctx, src, dst, begin, t.report)
		}
	}
	return uploadCopy(src, dst, begin, t.report)
}

func (t *cpTransfer) download(ctx context.Context, src, dst string, recursive bool) error {
	return downloadCopy(ctx, src, dst, recursive, t.begin(ctx), t.report)
}

func (t *endpoint) openCopyTransport(ctx context.Context) (*control.ControlClient, func(context.Context, string) (*control.BytesClient, error), error) {
	if socket, ok := strings.CutPrefix(t.serverEndpoint(), "unix://"); ok {
		if !filepath.IsAbs(socket) {
			return nil, nil, errors.New("an absolute Unix socket path is required")
		}
		client, err := control.OpenUnixControl(ctx, socket)
		return client, func(ctx context.Context, ticket string) (*control.BytesClient, error) {
			return control.OpenUnixBytes(ctx, socket, ticket)
		}, err
	}
	controlURL, err := t.url("/api/control")
	if err != nil {
		return nil, nil, err
	}
	dataURL, err := t.url("/api/data")
	if err != nil {
		return nil, nil, err
	}
	client, err := control.OpenControl(ctx, controlURL.String(), nil)
	return client, func(ctx context.Context, ticket string) (*control.BytesClient, error) {
		return control.OpenBytes(ctx, dataURL.String(), ticket, nil)
	}, err
}

type openCopy func(string, map[string]any) (*control.BytesClient, error)

func uploadCopy(src, dst string, open openCopy, progress *cpProgress) error {
	info, err := os.Stat(src)
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() {
		return errors.New("fixture upload requires a single regular file")
	}
	file, err := os.Open(src)
	if err != nil {
		return err
	}
	defer file.Close()
	opened, err := file.Stat()
	if err != nil {
		return err
	}
	if !os.SameFile(info, opened) {
		return errors.New("upload source changed")
	}
	h, err := tar.FileInfoHeader(opened, "")
	if err != nil {
		return err
	}
	h.Name = filepath.Base(src)
	stream, err := open("upload", map[string]any{"path": dst, "roots": 1, "entries": 1, "size": h.Size})
	if err != nil {
		return err
	}
	defer stream.Close()
	tw := tar.NewWriter(stream)
	if err = tw.WriteHeader(h); err != nil {
		return err
	}
	var dstWriter io.Writer = tw
	if progress != nil {
		progress.totals = filesystem.DownloadTotals{Roots: 1, Entries: 1, Size: h.Size}
		dstWriter = &cpProgressWriter{Writer: tw, progress: progress}
	}
	if _, err = io.CopyN(dstWriter, file, h.Size); err != nil {
		return err
	}
	if err = tw.Close(); err != nil {
		return err
	}
	if err = stream.CloseWrite(); err != nil {
		return err
	}
	return waitCopyEnd(stream)
}

func uploadDirectory(ctx context.Context, src, dst string, open openCopy, progress *cpProgress) error {
	totals, send, err := filesystem.PlanUploadTree(ctx, src)
	if err != nil {
		return err
	}
	// ? Directory progress uses planned totals and reports start and completion only.
	if progress != nil {
		progress.totals = totals
		progress.update(0, 0)
	}
	stream, err := open("upload", map[string]any{"path": dst, "roots": totals.Roots, "entries": totals.Entries, "size": totals.Size})
	if err != nil {
		return err
	}
	defer stream.Close()
	if err := send(ctx, stream); err != nil {
		return err
	}
	if err := stream.CloseWrite(); err != nil {
		return err
	}
	return waitCopyEnd(stream)
}

func downloadCopy(ctx context.Context, src, dst string, recursive bool, open openCopy, progress *cpProgress) error {
	stream, err := open("download", map[string]any{"paths": []string{src}, "recursive": recursive})
	if err != nil {
		return err
	}
	defer stream.Close()
	reader := downloadReader{stream}
	tr := tar.NewReader(reader)
	h, err := tr.Next()
	if err != nil {
		return err
	}
	if recursive && h.Typeflag == tar.TypeDir {
		progress.update(0, 0)
		return filesystem.ReceiveTree(ctx, tr, reader, h, dst, nil)
	}
	if h.Typeflag != tar.TypeReg || !filepath.IsLocal(h.Name) || filepath.Base(h.Name) != h.Name {
		return errors.New("fixture download requires a single regular file")
	}
	if info, err := os.Stat(dst); err == nil && info.IsDir() {
		dst = filepath.Join(dst, h.Name)
	}
	stage, err := os.CreateTemp(filepath.Dir(dst), ".spot-copy-*")
	if err != nil {
		return cpLocalError(dst, err)
	}
	defer os.Remove(stage.Name())
	defer stage.Close()
	var dstWriter io.Writer = stage
	if progress != nil {
		dstWriter = &cpProgressWriter{Writer: stage, progress: progress}
	}
	if _, err = io.Copy(dstWriter, tr); err != nil {
		return err
	}
	if _, err = tr.Next(); err != io.EOF {
		return errors.New("expected one download entry")
	}
	if err = waitCopyEnd(reader); err != nil {
		return err
	}
	if err = stage.Chmod(os.FileMode(h.Mode).Perm()); err != nil {
		return err
	}
	if !h.ModTime.IsZero() {
		if err = os.Chtimes(stage.Name(), h.ModTime, h.ModTime); err != nil {
			return err
		}
	}
	if err = stage.Close(); err != nil {
		return err
	}
	return os.Link(stage.Name(), dst)
}

func cpCloseError(prior, closeErr error) error {
	if prior != nil {
		return prior
	}
	return closeErr
}

func cpLocalError(path string, err error) error {
	return fmt.Errorf("local copy %s: %w", path, err)
}

type downloadReader struct{ stream *control.BytesClient }

func (r downloadReader) Read(p []byte) (int, error) { return r.stream.ReadDownload(p) }

func waitCopyEnd(r io.Reader) error {
	var b [1]byte
	_, err := io.ReadFull(r, b[:])
	if err == io.EOF {
		return nil
	}
	if err != nil {
		return err
	}
	return errors.New("unexpected bytes after transfer")
}
