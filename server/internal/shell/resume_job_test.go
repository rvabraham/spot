package shell

import (
	"os"
	"os/exec"
	"strings"
	"testing"
)

func TestResumeJobPassesArgumentsLiterallyAndReturnsToShell(t *testing.T) {
	fallback := exec.Command("/bin/sh")
	job := NewResumeJob(fallback, []string{"/usr/bin/printf", "%s", "literal; $(echo wrong)"}, t.TempDir(), t.TempDir())
	if job == nil {
		t.Fatal("no resume command")
	}
	out, err := job.CombinedOutput()
	if err != nil || !strings.Contains(string(out), "literal; $(echo wrong)") {
		t.Fatalf("resume job output %q: %v", out, err)
	}
	if _, err := os.Stat(job.TempDir); !os.IsNotExist(err) {
		t.Fatalf("resume job left its startup directory: %v", err)
	}
}
