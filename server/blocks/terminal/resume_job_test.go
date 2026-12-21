package terminal

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"
)

func TestResumeJobSweepAndExit(t *testing.T) {
	c := Creator{StateDir: t.TempDir()}
	root := filepath.Join(c.StateDir, "resume-jobs")
	stale := filepath.Join(root, "resume-job-old")
	keep := filepath.Join(root, "unrelated")
	for _, dir := range []string{stale, keep} {
		if err := os.MkdirAll(dir, 0700); err != nil {
			t.Fatal(err)
		}
		old := time.Now().Add(-2 * time.Minute)
		if err := os.Chtimes(dir, old, old); err != nil {
			t.Fatal(err)
		}
	}
	job := c.newResumeJob(exec.Command("/bin/sh"), exec.Command("/bin/echo"))
	if job == nil {
		t.Fatal("no shell job")
	}
	if _, err := os.Stat(stale); !os.IsNotExist(err) {
		t.Fatalf("stale job was retained: %v", err)
	}
	if _, err := os.Stat(keep); err != nil {
		t.Fatal(err)
	}
	watcher := ResumeJobWatcher{job: job}
	watcher.ForegroundChecked()
	if watcher.settled {
		t.Fatal("marked a pending job as started")
	}
	watcher.ShellExited()
	if _, err := os.Stat(job.TempDir); !os.IsNotExist(err) {
		t.Fatalf("resume job directory survives shell exit: %v", err)
	}
	watcher.ForegroundChecked()
	if !watcher.settled {
		t.Fatal("did not recognize the removed job directory")
	}
}
