package terminal

import (
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/rvabraham/spot/server/internal/shell"
)

func (c *Creator) resumeJobDir() (string, error) {
	if c.StateDir == "" {
		return "", nil
	}
	dir := filepath.Join(c.StateDir, "resume-jobs")
	c.sweepResumeJobsOnce(dir)
	return dir, os.MkdirAll(dir, 0700)
}

func (c *Creator) sweepResumeJobsOnce(dir string) {
	c.resumeSweep.Do(func() {
		if err := sweepResumeJobs(dir, time.Now()); err != nil && c.ResumeLogger != nil {
			c.ResumeLogger.Warn("could not sweep terminal resume jobs", "error", err)
		}
	})
}

func sweepResumeJobs(dir string, now time.Time) error {
	entries, err := os.ReadDir(dir)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	var result error
	for _, entry := range entries {
		if !entry.IsDir() || !strings.HasPrefix(entry.Name(), "resume-job-") {
			continue
		}
		info, err := entry.Info()
		if err == nil && now.Sub(info.ModTime()) >= time.Minute {
			err = os.RemoveAll(filepath.Join(dir, entry.Name()))
		}
		result = errors.Join(result, err)
	}
	return result
}

type ResumeJobWatcher struct {
	mu      sync.Mutex
	job     *shell.ResumeJob
	log     *slog.Logger
	settled bool
}

func (w *ResumeJobWatcher) ForegroundChecked() {
	if w == nil {
		return
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.settled {
		return
	}
	if !w.tempDirExists() {
		w.settled = true
		return
	}
}

func (w *ResumeJobWatcher) ShellExited() {
	if w == nil {
		return
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	if !w.settled && w.tempDirExists() {
		w.logNotStarted()
	}
	w.RemoveTempDir()
}

func (w *ResumeJobWatcher) tempDirExists() bool {
	_, err := os.Stat(w.job.TempDir)
	return !errors.Is(err, os.ErrNotExist)
}

func (w *ResumeJobWatcher) logNotStarted() {
	if w.log != nil {
		w.log.Warn("terminal resume job did not start")
	}
}

func (w *ResumeJobWatcher) RemoveTempDir() {
	if w == nil {
		return
	}
	if err := w.job.RemoveTempDir(); err != nil && w.log != nil {
		w.log.Warn("could not remove terminal resume job", "error", err)
	}
}
