package cli

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"time"

	"github.com/rvabraham/spot/server/internal/localendpoint"
	"github.com/spf13/cobra"
)

func (t *endpoint) newServerLogsCommand() *cobra.Command {
	var follow, all bool
	var lines int
	var stateDir string
	cmd := &cobra.Command{Use: "logs", Args: cobra.NoArgs, RunE: func(cmd *cobra.Command, _ []string) error {
		if lines < 1 {
			return errors.New("--lines must be greater than zero")
		}
		if all {
			lines = 0
		}
		return t.serverLogs(cmd.Context(), cmd.OutOrStdout(), stateDir, lines, follow)
	}}
	cmd.Flags().BoolVar(&follow, "follow", false, "follow appended log output until the server stops")
	cmd.Flags().BoolVar(&all, "all", false, "show the entire available detached log")
	cmd.Flags().IntVarP(&lines, "lines", "n", 200, "show the newest N log lines")
	cmd.Flags().StringVar(&stateDir, "state-dir", "", "read server logs below DIR")
	return cmd
}

func (t *endpoint) serverLogs(ctx context.Context, out io.Writer, stateDir string, lines int, follow bool) error {
	endpoint := t.server
	if endpoint == "" {
		endpoint = os.Getenv("SPOT_SERVER")
	}
	local, err := resolveLocalEndpoint(endpoint)
	if err != nil || local.Network == "unix" && !filepath.IsAbs(local.Address) {
		return errors.New("server logs requires an explicit local unix:// socket")
	}
	if local.Network == "npipe" {
		stateDir, err = windowsServerState(local, stateDir)
		if err != nil {
			return err
		}
	}
	if !filepath.IsAbs(stateDir) && (runtime.GOOS != "darwin" || stateDir != "") {
		return errors.New("server logs requires an explicit absolute --state-dir")
	}
	logPath := endpointLogPath(stateDir, local)
	if runtime.GOOS == "darwin" {
		_, logPath, err = macOSServerPaths(local, stateDir)
		if err != nil {
			return err
		}
	}
	f, err := openServerLog(logPath)
	if err != nil {
		return err
	}
	defer func() { _ = f.Close() }()
	info, err := f.Stat()
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() {
		return errors.New("server log is not a regular file")
	}
	offset, err := lastLogLinesOffset(f, info.Size(), lines)
	if err != nil {
		return err
	}
	end := info.Size()
	if _, err := io.Copy(out, io.NewSectionReader(f, offset, end-offset)); err != nil || !follow {
		return err
	}
	tick := time.NewTicker(30 * time.Millisecond)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return nil
		case <-tick.C:
		}
		next, err := os.Stat(logPath)
		if errors.Is(err, os.ErrNotExist) {
			if logServerStopped(ctx, local) {
				return nil
			}
			continue
		}
		if err != nil {
			return err
		}
		if !os.SameFile(info, next) {
			reopened, err := openServerLog(logPath)
			if err != nil {
				return err
			}
			_ = f.Close()
			f = reopened
			next, err = f.Stat()
			if err != nil {
				return err
			}
			if !next.Mode().IsRegular() {
				return errors.New("server log is not a regular file")
			}
			end = 0
		}
		if next.Size() < end {
			end = 0
		}
		n, err := io.Copy(out, io.NewSectionReader(f, end, next.Size()-end))
		if err != nil {
			return err
		}
		end += n
		info = next
		if logServerStopped(ctx, local) {
			return nil
		}
	}
}

func logServerStopped(ctx context.Context, local localendpoint.Endpoint) bool {
	if local.Network == "unix" {
		_, err := os.Lstat(local.Address)
		return errors.Is(err, os.ErrNotExist)
	}
	probe, cancel := context.WithTimeout(ctx, 10*time.Millisecond)
	defer cancel()
	conn, err := local.Dial(probe)
	if err == nil {
		_ = conn.Close()
	}
	return missingServerSocket(err)
}

func endpointLogPath(stateDir string, local localendpoint.Endpoint) string {
	if local.Network == "unix" {
		return serverLogPath(stateDir, local.Address)
	}
	hash := sha256.Sum256([]byte(local.String()))
	return filepath.Join(stateDir, "servers", fmt.Sprintf("%x.log", hash))
}

func serverLogPath(stateDir, socket string) string {
	endpoint := (&url.URL{Scheme: "unix", Path: socket}).String()
	hash := sha256.Sum256([]byte(endpoint))
	return filepath.Join(stateDir, "servers", fmt.Sprintf("%x.log", hash))
}

func lastLogLinesOffset(r io.ReaderAt, size int64, lines int) (int64, error) {
	if lines == 0 {
		return 0, nil
	}
	var buf [32 << 10]byte
	for end := size; end > 0; {
		start := max(0, end-int64(len(buf)))
		chunk := buf[:end-start]
		if _, err := r.ReadAt(chunk, start); err != nil {
			return 0, err
		}
		for i := len(chunk) - 1; i >= 0; i-- {
			if chunk[i] == '\n' && start+int64(i) != size-1 {
				lines--
				if lines == 0 {
					return start + int64(i) + 1, nil
				}
			}
		}
		end = start
	}
	return 0, nil
}
