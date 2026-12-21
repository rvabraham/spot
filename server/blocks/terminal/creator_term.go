package terminal

import (
	"os"
	"path/filepath"
	"sync"
	"time"
)

type TermDecision struct {
	Name, Reason, Entry, Directory string
}

func DecideTerm(home, override string) TermDecision {
	decision := examineTerm(home)
	if override != "" && override != "auto" {
		decision.Name, decision.Reason = override, "SPOT_TERM override"
	}
	return decision
}

func examineTerm(home string) TermDecision {
	decision := TermDecision{Name: "xterm-256color", Reason: "no account-local xterm-rex entry", Directory: filepath.Join(home, ".terminfo")}
	if home != "" {
		decision.examineHost()
	}
	return decision
}

func (d *TermDecision) examineHost() {
	for _, subdir := range []string{"x", "78"} {
		path := filepath.Join(d.Directory, subdir, "xterm-rex")
		if info, err := os.Stat(path); err == nil && info.Mode().IsRegular() && info.Size() > 0 {
			d.Entry = path
			d.Name, d.Reason = "xterm-rex", "account-local xterm-rex entry"
			return
		}
	}
}

func FillSystemEnv(env []string, term string) []string {
	env = setEnv(env, "TERM", EnvValue{Value: term})
	env = setEnv(env, "TERM_PROGRAM", EnvValue{Value: "spot"})
	return setEnv(env, "TERM_PROGRAM_VERSION", EnvValue{Unset: true})
}

type TermCache struct {
	mu             sync.Mutex
	decision       TermDecision
	home, override string
	expires        time.Time
	refreshing     bool
}

func (c *TermCache) Decide(home, override string) TermDecision {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.expires.IsZero() || c.home != home || c.override != override {
		c.home, c.override = home, override
		c.record(DecideTerm(home, override))
	} else if !time.Now().Before(c.expires) && !c.refreshing {
		c.refreshing = true
		go c.refresh(home, override)
	}
	return c.decision
}

func (c *TermCache) refresh(home, override string) {
	decision := DecideTerm(home, override)
	c.mu.Lock()
	defer c.mu.Unlock()
	c.refreshing = false
	if c.home == home && c.override == override {
		c.record(decision)
	}
}

func (c *TermCache) record(decision TermDecision) {
	c.decision = decision
	c.expires = time.Now().Add(time.Minute)
}
