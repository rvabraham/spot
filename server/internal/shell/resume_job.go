package shell

import (
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
)

type ResumeJob struct {
	*exec.Cmd
	TempDir string
}

func NewResumeJob(shell *exec.Cmd, argv []string, dir, root string) *ResumeJob {
	if shell == nil || len(shell.Args) == 0 || len(argv) == 0 || !filepath.IsAbs(argv[0]) {
		return nil
	}
	if !IsResumeShell(shell.Path) {
		return nil
	}
	for _, arg := range shell.Args[1:] {
		switch arg {
		case "-l", "-i", "-il", "-li":
		default:
			return nil
		}
	}
	temp, err := os.MkdirTemp(root, "resume-job-")
	if err != nil {
		return nil
	}
	scriptPath := filepath.Join(temp, "run")
	script := "/bin/rm -f -- " + shellWord(scriptPath) + "\n/bin/rmdir -- " + shellWord(temp) + "\n\"$@\"\nexec " + shellWord(shell.Path)
	for _, arg := range shell.Args[1:] {
		script += " " + shellWord(arg)
	}
	if err := os.WriteFile(scriptPath, []byte(script), 0600); err != nil {
		_ = os.RemoveAll(temp)
		return nil
	}
	job := exec.Command(shell.Path, append([]string{"-i", scriptPath}, argv...)...)
	job.Dir = dir
	job.Env = append(slices.DeleteFunc(slices.Clone(shell.Env), func(entry string) bool {
		return strings.HasPrefix(entry, "PWD=")
	}), "PWD="+dir)
	return &ResumeJob{Cmd: job, TempDir: temp}
}

func IsResumeShell(path string) bool {
	switch filepath.Base(path) {
	case "sh", "bash", "zsh", "dash", "ksh":
		return true
	default:
		return false
	}
}

func (j *ResumeJob) RemoveTempDir() error {
	if j == nil || j.TempDir == "" {
		return nil
	}
	return os.RemoveAll(j.TempDir)
}

func shellWord(word string) string {
	return "'" + strings.ReplaceAll(word, "'", "'\\''") + "'"
}
