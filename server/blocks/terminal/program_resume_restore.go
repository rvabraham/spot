package terminal

import (
	"os/exec"
	"slices"

	"github.com/rvabraham/spot/server/internal/programresume/resumerules"
	"github.com/rvabraham/spot/server/internal/programresume/trust"
	"github.com/rvabraham/spot/server/internal/shell"
)

type SavedResume struct {
	Rule     string   `json:"rule"`
	Command  []string `json:"command"`
	Dir      string   `json:"cwd"`
	Detected bool     `json:"detected,omitempty"`
}

func (s *SavedResume) CommandForRestore(policy *trust.Policy, shell *exec.Cmd) *exec.Cmd {
	if s == nil || len(s.Command) == 0 {
		return shell
	}
	var argv []string
	rules := resumerules.Set{Policy: policy}
	if s.Detected {
		argv = rules.CheckSavedDetected(s.Rule, s.Command, s.Dir)
	} else {
		argv = rules.CheckSaved(s.Rule, s.Command, s.Dir)
	}
	if len(argv) == 0 {
		return shell
	}
	cmd := exec.Command(argv[0], argv[1:]...)
	cmd.Dir = s.Dir
	cmd.Env = setEnv(slices.Clone(shell.Env), "PWD", EnvValue{Value: s.Dir})
	return cmd
}

func (c *Creator) PlanResume(s *SavedResume, fallback *exec.Cmd, options ShellOptions) (*exec.Cmd, *ResumeJobWatcher) {
	command := s.CommandForRestore(c.ProgramResumePolicy(), fallback)
	if command == fallback || options.Shell == "none" || len(options.Command) != 0 {
		return command, nil
	}
	if job := c.newResumeJob(fallback, command); job != nil {
		return job.Cmd, &ResumeJobWatcher{job: job, log: c.ResumeLogger}
	}
	return command, nil
}

func (c *Creator) newResumeJob(fallback, command *exec.Cmd) *shell.ResumeJob {
	root, err := c.resumeJobDir()
	if err != nil {
		return nil
	}
	return shell.NewResumeJob(fallback, command.Args, command.Dir, root)
}
