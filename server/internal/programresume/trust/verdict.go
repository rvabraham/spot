package trust

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
)

type Rule struct {
	Name    string
	Command []string
	Dirs    []string
	Detect  bool
}

type Policy struct {
	rules []Rule
}

func Compile(rules []Rule) (*Policy, error) {
	p := new(Policy)
	for _, rule := range rules {
		if rule.Name == "" || len(rule.Command) == 0 || !isCleanAbs(rule.Command[0]) {
			return nil, fmt.Errorf("resume rule requires a name and an absolute executable")
		}
		for _, dir := range rule.Dirs {
			if !isCleanAbs(dir) {
				return nil, fmt.Errorf("resume rule %q requires absolute directories", rule.Name)
			}
		}
		rule.Command = slices.Clone(rule.Command)
		rule.Dirs = slices.Clone(rule.Dirs)
		p.rules = append(p.rules, rule)
	}
	slices.SortFunc(p.rules, func(a, b Rule) int { return strings.Compare(a.Name, b.Name) })
	return p, nil
}

func (p *Policy) Check(command []string, executable, dir string) (string, []string) {
	return p.check(command, executable, dir, false)
}

func (p *Policy) CanDetect() bool {
	return p != nil && slices.ContainsFunc(p.rules, func(r Rule) bool { return r.Detect })
}

func (p *Policy) Detect(command []string, executable, dir string) (string, []string) {
	return p.check(command, executable, dir, true)
}

func (p *Policy) check(command []string, executable, dir string, detect bool) (string, []string) {
	if p == nil || len(command) == 0 || !isCleanAbs(executable) || !isCleanAbs(dir) {
		return "", nil
	}
	for _, rule := range p.rules {
		if detect && !rule.Detect {
			continue
		}
		name := rule.Command[0]
		if (command[0] != name && command[0] != filepath.Base(name)) ||
			!slices.Equal(command[1:], rule.Command[1:]) {
			continue
		}
		want, err := os.Stat(name)
		if err != nil || !executableFile(name, want) {
			continue
		}
		have, err := os.Stat(executable)
		if err != nil || !os.SameFile(want, have) || !rule.allowsDir(dir) {
			continue
		}
		return rule.Name, slices.Clone(rule.Command)
	}
	return "", nil
}

func (p *Policy) Enabled() bool { return p != nil && len(p.rules) != 0 }

func (p *Policy) CheckSaved(name string, command []string, dir string) []string {
	return p.checkSaved(name, command, dir, false)
}

func (p *Policy) CheckSavedDetected(name string, command []string, dir string) []string {
	return p.checkSaved(name, command, dir, true)
}

func (p *Policy) checkSaved(name string, command []string, dir string, detected bool) []string {
	if p == nil || len(command) == 0 || !isCleanAbs(dir) {
		return nil
	}
	for _, rule := range p.rules {
		if rule.Name == name && (!detected || rule.Detect) && slices.Equal(rule.Command, command) && rule.allowsDir(dir) {
			info, err := os.Stat(rule.Command[0])
			if err == nil && executableFile(rule.Command[0], info) {
				return slices.Clone(rule.Command)
			}
		}
	}
	return nil
}

func executableFile(path string, info os.FileInfo) bool {
	if !info.Mode().IsRegular() {
		return false
	}
	if runtime.GOOS == "windows" {
		ext := filepath.Ext(path)
		return strings.EqualFold(ext, ".exe") || strings.EqualFold(ext, ".com")
	}
	return info.Mode().Perm()&0111 != 0
}

func (r Rule) allowsDir(dir string) bool {
	canonical, err := filepath.EvalSymlinks(dir)
	if err != nil {
		return false
	}
	info, err := os.Stat(canonical)
	if err != nil || !info.IsDir() {
		return false
	}
	if len(r.Dirs) == 0 {
		return true
	}
	return slices.ContainsFunc(r.Dirs, func(root string) bool {
		root, err := filepath.EvalSymlinks(root)
		return err == nil && within(root, canonical)
	})
}

func within(root, path string) bool {
	rel, err := filepath.Rel(root, path)
	return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

func isCleanAbs(path string) bool {
	return filepath.IsAbs(path) && filepath.Clean(path) == path
}
