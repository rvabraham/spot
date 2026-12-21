package terminal

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/rvabraham/spot/server/blocks/terminal/internal/resumestore"
	"github.com/rvabraham/spot/server/internal/netapi"
	"github.com/rvabraham/spot/server/internal/programresume/resumerules"
	"github.com/rvabraham/spot/server/internal/programresume/trust"
)

type ResumeRecord struct {
	Owner struct {
		PID  int    `json:"pid"`
		Name string `json:"name"`
	} `json:"owner"`
	Program         string    `json:"program"`
	ReportedAt      time.Time `json:"reported_at"`
	Command         []string  `json:"command,omitempty"`
	ReportedCommand []string  `json:"reported_command,omitempty"`
	Chosen          bool      `json:"chosen,omitempty"`
	Trusted         bool      `json:"trusted,omitempty"`
	Rule            string    `json:"rule,omitempty"`
	Cwd             string    `json:"cwd,omitempty"`
	Source          string    `json:"source,omitempty"`
}

type ResumeReports struct {
	Token      string
	store      resumestore.Store
	policy     *trust.Policy
	selected   *SavedResume
	ownerNames *resumeOwnerNames
}

type resumeOwnerNames struct {
	mu    sync.Mutex
	names map[int]struct{ start, name string }
}

func (n *resumeOwnerNames) lookup(pid int, start string) string {
	if n == nil || start == "" {
		return ""
	}
	n.mu.Lock()
	defer n.mu.Unlock()
	if processStart(pid) != start {
		delete(n.names, pid)
		return ""
	}
	if entry := n.names[pid]; entry.start == start {
		return entry.name
	}
	name := filepath.Base(processExecutable(pid))
	if name == "." || processStart(pid) != start {
		return ""
	}
	if len(n.names) >= 32 {
		clear(n.names)
	}
	n.names[pid] = struct{ start, name string }{start, name}
	return name
}

func (r *ResumeReports) Start(token string, subscribe func(func()) func(), refresh func()) func() {
	r.Token = token
	r.ownerNames = &resumeOwnerNames{names: make(map[int]struct{ start, name string })}
	if subscribe != nil {
		return subscribe(refresh)
	}
	return func() {}
}

func (r *ResumeReports) HandleReport(value string, emit func(string, any), refresh func(int)) {
	if pid := r.Report(value, emit); pid != 0 && refresh != nil {
		refresh(pid)
	}
}

func (r *ResumeReports) Records() ResumeRecords {
	return r.records(true)
}

func (r *ResumeReports) records(commands bool) ResumeRecords {
	out := r.resumeRecordsOf(r.store.Records(), commands)
	if record, ok := r.store.Detected(); ok {
		item := r.resumeRecordsOf([]resumestore.Record{record}, commands)[0]
		item.Source = "detected"
		out = append(out, item)
	}
	return ResumeRecords{out}
}

func (r *ResumeReports) RecordsAPI(ctx context.Context, args []byte, process ProcessResponse, policy *trust.Policy) (ResumeRecords, error) {
	if err := ctx.Err(); err != nil {
		return ResumeRecords{}, err
	}
	if err := netapi.DecodeArgs(args, &struct{}{}); err != nil {
		return ResumeRecords{}, err
	}
	return r.programResumeRecordList(process, policy), nil
}

func (r *ResumeReports) programResumeRecordList(process ProcessResponse, policy *trust.Policy) ResumeRecords {
	readback := *r
	readback.Redetect(process, policy, nil)
	return readback.programResumeRecordsOf(process.Foreground, readback.selected, true)
}

func (r *ResumeReports) programResumeRecordsOf(owner *ProcessInfo, selected *SavedResume, commands bool) ResumeRecords {
	result := r.records(commands)
	if owner != nil && selected != nil {
		for i := range result.Records {
			item := &result.Records[i]
			if item.Owner.PID == owner.PID && (item.Source == "detected") == selected.Detected {
				item.Owner.Name = owner.Name
				item.Chosen, item.Trusted = true, true
				item.Rule, item.Cwd = selected.Rule, selected.Dir
				if commands && !slices.Equal(item.Command, selected.Command) {
					item.ReportedCommand, item.Command = item.Command, selected.Command
				}
			}
		}
	}
	return result
}

func (r *ResumeReports) Apply(value string) int {
	pid, _ := r.apply(value)
	return pid
}

func (r *ResumeReports) apply(value string) (int, string) {
	body, signature, ok := strings.Cut(value, ":mac=")
	if !ok || r.Token == "" || len(signature) != 64 || strings.ToLower(signature) != signature {
		return 0, ""
	}
	mac, err := hex.DecodeString(signature)
	sum := sha256.Sum256([]byte(body + ":" + r.Token))
	if err != nil || subtle.ConstantTimeCompare(mac, sum[:]) != 1 {
		return 0, ""
	}
	fields := make(map[string]string)
	malformed := false
	for _, pair := range strings.Split(body, ":") {
		key, value, ok := strings.Cut(pair, "=")
		if _, duplicate := fields[key]; duplicate && (key == "pid" || key == "time") {
			return 0, ""
		} else if !ok || duplicate || key == "mac" || !resumeKey(key) ||
			strings.ContainsFunc(value, func(c rune) bool {
				return !(c >= 'A' && c <= 'Z' || c >= 'a' && c <= 'z' || c >= '0' && c <= '9' ||
					strings.ContainsRune("_.,+/=-", c))
			}) {
			malformed = true
		}
		fields[key] = value
	}
	pid, pidErr := strconv.Atoi(fields["pid"])
	seconds, timeErr := strconv.ParseInt(fields["time"], 10, 64)
	if pidErr != nil || pid < 1 || strconv.Itoa(pid) != fields["pid"] ||
		timeErr != nil || seconds < 1 || strconv.FormatInt(seconds, 10) != fields["time"] {
		return 0, ""
	}
	at := time.Unix(seconds, 0).UTC()
	if delta := time.Since(at); delta > time.Minute || delta < -time.Minute {
		return 0, ""
	}
	start := processStart(pid)
	reject := func() (int, string) {
		if r.store.Apply(resumestore.Record{PID: pid, Start: start, At: at}) {
			return pid, "rejected"
		}
		return 0, ""
	}
	argvText, hasArgv := fields["argv"]
	clear, hasClear := fields["clear"]
	if malformed || hasArgv == hasClear || hasClear && clear != "1" {
		return reject()
	}
	for _, need := range strings.Split(fields["need"], ",") {
		switch need {
		case "", "pid", "time", "argv", "cwd", "clear", "need", "mac":
		default:
			return reject()
		}
	}
	record := resumestore.Record{PID: pid, Start: start, At: at}
	if cwd, ok := fields["cwd"]; ok {
		path, valid := decodeResumeText(cwd)
		if !valid || !filepath.IsAbs(path) {
			return reject()
		}
		record.Dir = path
	}
	if hasArgv {
		record.Command = decodeResumeArgs(argvText)
		if len(record.Command) == 0 || !resumeProgram(record.Command[0]) {
			return reject()
		}
	}
	if !r.store.Apply(record) {
		return 0, ""
	}
	if hasClear {
		return pid, "clear"
	}
	return pid, "report"
}

func resumeKey(key string) bool {
	return key != "" && !strings.ContainsFunc(key, func(c rune) bool { return c < 'a' || c > 'z' })
}

func resumeProgram(name string) bool {
	return filepath.IsAbs(name) || name != "" && name != "." && name != ".." &&
		!strings.HasPrefix(name, "-") && !strings.ContainsRune(name, filepath.Separator)
}

func decodeResumeArgs(argvText string) []string {
	var command []string
	for _, arg := range strings.Split(argvText, ",") {
		text, ok := decodeResumeText(arg)
		if !ok {
			return nil
		}
		command = append(command, text)
	}
	return command
}

func decodeResumeText(arg string) (string, bool) {
	enc := base64.RawStdEncoding.Strict()
	if strings.ContainsRune(arg, '=') {
		enc = base64.StdEncoding.Strict()
	}
	raw, err := enc.DecodeString(arg)
	if err != nil || !utf8.Valid(raw) || strings.ContainsAny(arg, "\r\n") {
		return "", false
	}
	text := string(raw)
	return text, !strings.ContainsFunc(text, func(r rune) bool { return r < 32 || r >= 127 && r <= 159 })
}

func (r *ResumeReports) Pick(process ProcessResponse, policy *trust.Policy) *SavedResume {
	return r.programResumeToSave(process, policy)
}

func (r *ResumeReports) programResumeToSave(process ProcessResponse, policy *trust.Policy) *SavedResume {
	foreground := programResumeForeground(process)
	_, detected := detectProgramResume(foreground, policy)
	return r.pick(foreground, policy, detected)
}

func (r *ResumeReports) pick(foreground *ProcessInfo, policy *trust.Policy, detected *SavedResume) *SavedResume {
	if foreground == nil || foreground.start == "" || foreground.start != processStart(foreground.PID) {
		return nil
	}
	record, ok := r.store.Pick(foreground.PID, foreground.start)
	if !ok {
		return detected
	}
	dir := record.Dir
	if dir == "" {
		dir = foreground.Cwd
	}
	name, command := policy.Check(record.Command, foreground.verifiedExecutable, dir)
	if len(command) == 0 {
		return nil
	}
	return resumeToSave(name, command, dir)
}

func (r *ResumeReports) CheckOwners(emit func(string, any)) {
	if r.store.CheckOwners(processStart) {
		r.emitProgramResumeState("owner_exited", emit)
	}
}

func detectProgramResume(foreground *ProcessInfo, policy *trust.Policy) (resumestore.Record, *SavedResume) {
	rules := resumerules.Set{Policy: policy}
	if foreground != nil && rules.CanDetect() {
		args := foreground.resumeArgs()
		if name, command := rules.Detect(args, foreground.verifiedExecutable, foreground.Cwd); len(command) != 0 {
			return resumestore.Record{PID: foreground.PID, Start: foreground.start, At: time.Now().UTC(),
					Command: args, Dir: foreground.Cwd},
				&SavedResume{Rule: name, Command: command, Dir: foreground.Cwd, Detected: true}
		}
	}
	return resumestore.Record{}, nil
}

func (r *ResumeReports) Redetect(process ProcessResponse, policy *trust.Policy, emit func(string, any)) {
	foreground := programResumeForeground(process)
	record, detected := detectProgramResume(foreground, policy)
	detectedChanged := r.store.Detect(record)
	policyChanged := r.policy != policy
	hadPolicy := r.policy.Enabled()
	r.policy = policy
	selectionChanged := r.repickProgramResume(foreground, policy, detected)
	if emit == nil {
		return
	}
	if policyChanged && (hadPolicy || policy.Enabled()) {
		r.programResumeRulesChanged(foreground, emit)
	} else if detectedChanged || selectionChanged {
		r.programResumeChangedAction(foreground, "report", emit)
	}
}

func (r *ResumeReports) programResumeRulesChanged(owner *ProcessInfo, emit func(string, any)) {
	r.programResumeChangedAction(owner, "rules_changed", emit)
}

func (r *ResumeReports) repickProgramResume(owner *ProcessInfo, policy *trust.Policy, detected *SavedResume) bool {
	return r.setProgramResumePick(r.pick(owner, policy, detected))
}

func (r *ResumeReports) programResumeChangedAction(owner *ProcessInfo, reason string, emit func(string, any)) {
	emit("program_resume_changed", ResumeChanged{r.programResumeRecordsOf(owner, r.selected, false), reason})
}

func (r *ResumeReports) setProgramResumePick(next *SavedResume) bool {
	if equalResume(r.selected, next) {
		return false
	}
	r.selected = next
	return true
}

func equalResume(a, b *SavedResume) bool {
	if a == nil || b == nil {
		return a == b
	}
	return a.Rule == b.Rule && a.Dir == b.Dir && a.Detected == b.Detected && slices.Equal(a.Command, b.Command)
}

func (r *ResumeReports) emitProgramResumeState(reason string, emit func(string, any)) {
	emit("program_resume_changed", r.Change(reason))
}

func resumeToSave(name string, command []string, dir string) *SavedResume {
	return &SavedResume{Rule: name, Command: command, Dir: dir}
}

func programResumeForeground(process ProcessResponse) *ProcessInfo {
	fg := process.Foreground
	if process.LastExit != nil || process.Child == nil || fg == nil || fg.UID != process.Child.UID {
		return nil
	}
	if fg.PID == process.Child.PID {
		return fg
	}
	if len(process.Ancestors) != 1 || process.Ancestors[0].PID != process.Child.PID {
		return nil
	}
	path, err := filepath.EvalSymlinks(process.Child.verifiedExecutable)
	if err != nil {
		return nil
	}
	switch path {
	case "/bin/bash", "/bin/sh", "/bin/zsh", "/bin/dash", "/bin/ksh",
		"/usr/bin/bash", "/usr/bin/sh", "/usr/bin/zsh", "/usr/bin/dash", "/usr/bin/ksh":
		return fg
	}
	return nil
}

type ResumeRecords struct {
	Records []ResumeRecord `json:"records"`
}

type ResumeChanged struct {
	ResumeRecords
	Reason string `json:"reason"`
}

func (r *ResumeReports) Change(reason string) ResumeChanged {
	return ResumeChanged{r.records(false), reason}
}

func (r *ResumeReports) Report(value string, emit func(string, any)) int {
	pid, reason := r.apply(value)
	if pid != 0 {
		r.programResumeChanged(reason, emit)
	}
	return pid
}

func (r *ResumeReports) programResumeChanged(reason string, emit func(string, any)) {
	r.emitProgramResumeState(reason, emit)
}

func (r *ResumeReports) resumeRecordsOf(in []resumestore.Record, commands bool) []ResumeRecord {
	out := make([]ResumeRecord, 0, len(in))
	for _, record := range in {
		item := ResumeRecord{Program: filepath.Base(record.Command[0]), ReportedAt: record.At, Cwd: record.Dir}
		item.Owner.PID = record.PID
		item.Owner.Name = r.ownerNames.lookup(record.PID, record.Start)
		if commands {
			item.Command = slices.Clone(record.Command)
		}
		out = append(out, item)
	}
	return out
}
