package terminal

import (
	"context"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"
)

type ProcessInfo struct {
	PID                int    `json:"pid"`
	UID                int    `json:"user_id"`
	User               string `json:"user,omitempty"`
	Name               string `json:"name"`
	Path               string `json:"path,omitempty"`
	InvokedPath        string `json:"invoked_path,omitempty"`
	Argv0              string `json:"argv0,omitempty"`
	Script             string `json:"script,omitempty"`
	Cwd                string `json:"cwd,omitempty"`
	inExec             bool
	start              string
	verifiedExecutable string
}

type ProcessEntry struct {
	ProcessInfo
	Parent int
	Group  int
}

type Exit struct {
	Code  int    `json:"exit_code"`
	Error string `json:"error,omitempty"`
}

func ChildExit(code int, err error) *Exit {
	exit := &Exit{Code: code}
	if err != nil {
		exit.Error = err.Error()
	}
	return exit
}

func PublishExit(ctx context.Context, exit *Exit, emit func(string, any)) {
	if ctx.Err() == nil {
		emit("child_exited", exit)
	}
}

type ProcessResponse struct {
	LastExit        *Exit         `json:"last_exit"`
	Child           *ProcessInfo  `json:"child,omitempty"`
	Foreground      *ProcessInfo  `json:"foreground,omitempty"`
	Ancestors       []ProcessInfo `json:"ancestors,omitempty"`
	Home            string        `json:"home,omitempty"`
	ForegroundGroup int           `json:"-"`
}

func DescribeProcess(ctx context.Context, child, group int, home string, exit *Exit) ProcessResponse {
	return describeProcess(ctx, child, group, home, exit, ProcessTable)
}

const foregroundSampleTTL = 40 * time.Millisecond

type ProcessSampler struct {
	mu    sync.Mutex
	table map[int]ProcessEntry
	at    time.Time
}

func (s *ProcessSampler) Describe(ctx context.Context, child, group int, home string, exit *Exit) ProcessResponse {
	return describeProcess(ctx, child, group, home, exit, s.sample)
}

func (s *ProcessSampler) sample(ctx context.Context) (map[int]ProcessEntry, error) {
	return s.sampleWith(ctx, time.Now, ProcessTable)
}

func (s *ProcessSampler) sampleWith(ctx context.Context, now func() time.Time, load func(context.Context) (map[int]ProcessEntry, error)) (map[int]ProcessEntry, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if s.table != nil && now().Sub(s.at) < foregroundSampleTTL {
		return s.table, nil
	}
	table, err := load(ctx)
	if err != nil {
		return nil, err
	}
	s.table, s.at = table, now()
	return table, nil
}

func describeProcess(ctx context.Context, child, group int, home string, exit *Exit, load func(context.Context) (map[int]ProcessEntry, error)) ProcessResponse {
	out := ProcessResponse{LastExit: exit, Home: home, ForegroundGroup: group}
	if exit != nil || child == 0 {
		return out
	}
	ctx, cancel := context.WithTimeout(ctx, time.Second)
	defer cancel()
	if group == child {
		if info, ok := darwinProcessGroupLeader(child); ok {
			info = info.Describe(ctx)
			out.Child, out.Foreground = &info, &info
			return out
		}
	}
	table, err := load(ctx)
	if err != nil {
		return out
	}
	if entry, ok := table[child]; ok {
		info := entry.ProcessInfo.Describe(ctx)
		out.Child = &info
	}
	if foreground, ancestors := ForegroundCommand(table, group, child); foreground == child {
		out.Foreground = out.Child
	} else if foreground != 0 {
		info := table[foreground].ProcessInfo.Describe(ctx)
		out.Foreground = &info
		out.Ancestors = ancestors
	}
	return out
}

type ProcessRef struct {
	PID  int    `json:"pid"`
	Name string `json:"name"`
}

func (p *ProcessInfo) Ref() *ProcessRef {
	if p == nil {
		return nil
	}
	return &ProcessRef{PID: p.PID, Name: p.Name}
}

type ProcessChanged struct {
	Generation uint64        `json:"generation"`
	Foreground *ProcessInfo  `json:"foreground,omitempty"`
	Ancestors  []ProcessInfo `json:"ancestors,omitempty"`
}

type ForegroundTracker struct {
	last           *ProcessRef
	identity       foregroundIdentity
	seen           foregroundIdentity
	generation     uint64
	readInExec     func(int) bool
	readStat       func(int) (parent int, name string, ok bool)
	execChecks     int
	forkChecks     int
	newObservation bool
}

const (
	maxExecFollowUps = 50
	maxForkFollowUps = 20
)

func (t *ForegroundTracker) inExec(pid int) bool {
	if t.readInExec != nil {
		return t.readInExec(pid)
	}
	return processInExec(pid)
}

type foregroundIdentity struct {
	pid       int
	name, cwd string
	start     string
	inExec    bool
}

func readForegroundIdentity(info *ProcessInfo) foregroundIdentity {
	if info == nil {
		return foregroundIdentity{}
	}
	return foregroundIdentity{info.PID, info.Name, info.Cwd, info.start, info.inExec}
}

func (t *ForegroundTracker) Update(foreground *ProcessInfo, ancestors []ProcessInfo) (ProcessChanged, bool) {
	identity := readForegroundIdentity(foreground)
	t.newObservation = t.seen != identity
	t.seen = identity
	if identity == t.identity {
		return ProcessChanged{}, false
	}
	t.identity = identity
	t.last = foreground.Ref()
	t.generation++
	return ProcessChanged{t.generation, foreground, ancestors}, true
}

func (t *ForegroundTracker) Current() *ProcessRef { return t.last }

func (t *ForegroundTracker) Forget(pid int) {
	if pid != t.seen.pid {
		t.seen = foregroundIdentity{}
	}
}

func (t *ForegroundTracker) NeedsFollowUp(foreground *ProcessInfo, changed bool) bool {
	if changed || t.newObservation {
		t.execChecks, t.forkChecks = 0, 0
	}
	if foreground == nil {
		return false
	}
	followUp := t.identity.inExec && t.execChecks < maxExecFollowUps
	if followUp {
		t.execChecks++
	}
	if (changed || t.newObservation || t.forkChecks != 0) && t.forkChecks < maxForkFollowUps {
		stat := t.readStat
		if stat == nil {
			stat = processShortStat
		}
		if unexecedFork(foreground.PID, foreground.Name, stat) {
			t.forkChecks++
			return true
		}
	}
	return followUp
}

func unexecedFork(pid int, name string, stat func(int) (int, string, bool)) bool {
	parent, _, ok := stat(pid)
	if !ok || parent < 2 {
		return false
	}
	_, parentName, ok := stat(parent)
	return ok && parentName == name
}

func (t *ForegroundTracker) Check(process ProcessResponse, status ProgramStatusStore, emit func(string, any)) (changed, followUp bool) {
	if process.LastExit != nil || emit == nil {
		return false, false
	}
	changed = t.Publish(process.Foreground, process.Ancestors, status, emit)
	return changed, t.NeedsFollowUp(process.Foreground, changed)
}

func (t *ForegroundTracker) Publish(foreground *ProcessInfo, ancestors []ProcessInfo, status ProgramStatusStore, emit func(string, any)) bool {
	if foreground != nil {
		current := *foreground
		current.inExec = t.inExec(current.PID)
		foreground = &current
	}
	event, changed := t.Update(foreground, ancestors)
	if changed {
		t.processChangedAction(event, status, emit)
	}
	return changed
}

func (t *ForegroundTracker) processChangedAction(event ProcessChanged, status ProgramStatusStore, emit func(string, any)) {
	status.ForegroundChanged(t.Current(), emit)
	emit("process_changed", event)
}

func ProcessWorkingDir(foreground, child *ProcessInfo) string {
	if foreground != nil && foreground.Cwd != "" {
		return foreground.Cwd
	}
	if child != nil {
		return child.Cwd
	}
	return ""
}

func WorkingDir(foreground, child *ProcessInfo, home, fallback string) string {
	if dir := ProcessWorkingDir(foreground, child); dir != "" {
		return dir
	}
	if home != "" {
		return home
	}
	return fallback
}

func ProcessTable(ctx context.Context) (map[int]ProcessEntry, error) {
	out, err := exec.CommandContext(ctx, "ps", "-axo", "pid=,ppid=,pgid=,uid=,user=,comm=").Output()
	if err != nil {
		return nil, err
	}
	return parseProcessTable(string(out)), nil
}

func parseProcessTable(out string) map[int]ProcessEntry {
	table := make(map[int]ProcessEntry)
	for _, line := range strings.Split(out, "\n") {
		fields := strings.Fields(line)
		if len(fields) < 6 {
			continue
		}
		var values [4]int
		valid := true
		for i := range values {
			n, err := strconv.Atoi(fields[i])
			if err != nil || n < 0 {
				valid = false
				break
			}
			values[i] = n
		}
		if !valid || values[0] == 0 {
			continue
		}
		command := strings.Join(fields[5:], " ")
		info := ProcessInfo{PID: values[0], UID: values[3], User: fields[4], Name: filepath.Base(command)}
		if filepath.IsAbs(command) {
			info.Path = command
		}
		table[info.PID] = ProcessEntry{ProcessInfo: info, Parent: values[1], Group: values[2]}
	}
	return table
}

func (p ProcessInfo) Describe(ctx context.Context) ProcessInfo {
	start := processStart(p.PID)
	executable := p.Path
	var argv0, script string
	if runtime.GOOS == "linux" {
		base := "/proc/" + strconv.Itoa(p.PID)
		if path, err := os.Readlink(base + "/exe"); err == nil {
			executable = path
			p.verifiedExecutable = base + "/exe"
		}
		p.Cwd, _ = os.Readlink(base + "/cwd")
		argv0, script = readProcessArgs(base+"/cmdline", executable)
	} else if runtime.GOOS == "darwin" {
		p.verifiedExecutable = processExecutable(p.PID)
		if cwd, supported := darwinProcessCwd(p.PID); supported {
			p.Cwd = cwd
		} else {
			out, _ := exec.CommandContext(ctx, "/usr/sbin/lsof", "-a", "-p", strconv.Itoa(p.PID), "-d", "cwd", "-Fn").Output()
			for _, line := range strings.Split(string(out), "\n") {
				if strings.HasPrefix(line, "n/") {
					p.Cwd = line[1:]
					break
				}
			}
		}
	}
	if path, err := filepath.EvalSymlinks(executable); executable != "" && err == nil {
		p.Path, p.Name = path, filepath.Base(path)
	}
	p.Argv0 = sanitizeArgv0(argv0)
	p.InvokedPath = invokedPath(argv0, p.Cwd, p.Path)
	p.Script = scriptPath(script, p.Cwd)
	if start != "" && start == processStart(p.PID) {
		p.start = start
	} else {
		p.verifiedExecutable = ""
	}
	return p
}

func readProcessArgs(path, executable string) (string, string) {
	f, err := os.Open(path)
	if err != nil {
		return "", ""
	}
	defer f.Close()
	buf, err := io.ReadAll(io.LimitReader(f, 4096))
	if err != nil {
		return "", ""
	}
	arg, rest, _ := strings.Cut(string(buf), "\x00")
	first, _, complete := strings.Cut(rest, "\x00")
	if complete && first != "" && !strings.HasPrefix(first, "-") {
		name := strings.TrimRight(filepath.Base(executable), "0123456789.")
		switch name {
		case "python", "node", "ruby", "perl", "bash", "sh", "zsh":
			return arg, first
		}
	}
	return arg, ""
}

func scriptPath(name, cwd string) string {
	if name == "" {
		return ""
	}
	if !filepath.IsAbs(name) {
		if !filepath.IsAbs(cwd) {
			return ""
		}
		name = filepath.Join(cwd, name)
	}
	name = filepath.Clean(name)
	if info, err := os.Stat(name); err == nil && info.Mode().IsRegular() {
		return name
	}
	return ""
}

func sanitizeArgv0(arg string) string {
	arg = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return -1
		}
		return r
	}, strings.ToValidUTF8(arg, ""))
	if len(arg) <= 256 {
		return arg
	}
	end := 256
	for !utf8.RuneStart(arg[end]) {
		end--
	}
	return arg[:end]
}

func invokedPath(argv0, cwd, executable string) string {
	if executable == "" || argv0 == "" {
		return ""
	}
	if !filepath.IsAbs(argv0) {
		if cwd == "" || !strings.ContainsRune(argv0, filepath.Separator) {
			return ""
		}
		argv0 = filepath.Join(cwd, argv0)
	}
	actual, err := os.Stat(executable)
	if err != nil {
		return ""
	}
	invoked, err := os.Stat(argv0)
	if err != nil || !os.SameFile(actual, invoked) {
		return ""
	}
	return filepath.Clean(argv0)
}

func DescribeAncestors(table map[int]ProcessEntry, foreground, child int) []ProcessInfo {
	if foreground == child {
		return nil
	}
	var ancestors []ProcessInfo
	for len(ancestors) < 16 {
		entry, ok := table[foreground]
		if !ok {
			return nil
		}
		parent, ok := table[entry.Parent]
		if !ok {
			return nil
		}
		ancestors = append(ancestors, parent.ProcessInfo)
		if parent.PID == child {
			return ancestors
		}
		foreground = parent.PID
	}
	return nil
}

func ForegroundCommand(table map[int]ProcessEntry, group, child int) (int, []ProcessInfo) {
	if group <= 0 {
		return 0, nil
	}
	best := 0
	var ancestors []ProcessInfo
	for pid, entry := range table {
		if entry.Group != group {
			continue
		}
		chain := DescribeAncestors(table, pid, child)
		if pid != child && chain == nil {
			continue
		}
		if pid == group {
			return pid, chain
		}
		if best == 0 || len(chain) < len(ancestors) || len(chain) == len(ancestors) && pid < best {
			best, ancestors = pid, chain
		}
	}
	return best, ancestors
}
