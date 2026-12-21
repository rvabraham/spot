//go:build darwin && cgo

package terminal

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"testing"
)

func TestDarwinProcessCwd(t *testing.T) {
	cwd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	want, err := filepath.EvalSymlinks(cwd)
	if err != nil {
		t.Fatal(err)
	}
	if got, supported := darwinProcessCwd(os.Getpid()); !supported || got != want {
		t.Fatalf("current process cwd = %q (supported %v), want %q", got, supported, want)
	}
}

func TestDarwinDescribeChildGroupLeader(t *testing.T) {
	cmd := exec.Command("/bin/sleep", "10")
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = cmd.Process.Kill(); _ = cmd.Wait() }()
	pid := cmd.Process.Pid
	ctx := context.Background()
	table, err := ProcessTable(ctx)
	if err != nil {
		t.Fatal(err)
	}
	want := table[pid].ProcessInfo.Describe(ctx)
	got := DescribeProcess(ctx, pid, pid, "", nil)
	if got.Child == nil || got.Foreground == nil || *got.Child != want || *got.Foreground != want || len(got.Ancestors) != 0 {
		t.Fatalf("group leader: child %+v, foreground %+v, ancestors %+v; want %+v", got.Child, got.Foreground, got.Ancestors, want)
	}
}
