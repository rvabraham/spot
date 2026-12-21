package terminal

import (
	"cmp"
	"encoding/base64"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

const ProgramStatusQueryReply = "\x1b]7501;?:states=idle,working,done,blocked,error:kinds=permission,question,auth\x1b\\"

type ProgramStatusRecord struct {
	ID           string      `json:"id,omitempty"`
	State        string      `json:"state"`
	Kind         string      `json:"kind,omitempty"`
	Progress     *int        `json:"progress,omitempty"`
	App          string      `json:"app,omitempty"`
	EffectiveApp string      `json:"effective_app,omitempty"`
	Title        string      `json:"title,omitempty"`
	Message      string      `json:"msg,omitempty"`
	UpdatedAt    time.Time   `json:"updated_at"`
	Owner        *ProcessRef `json:"owner,omitempty"`
}

type ProgramStatusChanged struct {
	ID     string              `json:"id,omitempty"`
	Record ProgramStatusRecord `json:"record"`
	Reason string              `json:"reason"`
}

type ProgramStatusRemoved struct {
	IDs    []string `json:"ids"`
	Reason string   `json:"reason"`
}

type ProgramStatusResp struct {
	Records []ProgramStatusRecord `json:"records"`
}

type ProgramStatusStore map[string]ProgramStatusRecord

func statusSegment(s string) bool {
	return s != "" && len(s) <= 32 && strings.IndexFunc(s, func(r rune) bool {
		return !((r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || strings.ContainsRune("_.+-", r))
	}) == -1
}

func statusID(s string) bool {
	if len(s) > 128 || strings.Count(s, "/") >= 8 {
		return false
	}
	for _, part := range strings.Split(s, "/") {
		if !statusSegment(part) {
			return false
		}
	}
	return true
}

func statusText(s string, encoded, decoded int) (string, bool) {
	if len(s) > encoded {
		return "", false
	}
	encoding := base64.RawStdEncoding
	if strings.HasSuffix(s, "=") {
		encoding = base64.StdEncoding
	}
	b, err := encoding.DecodeString(s)
	return string(b), err == nil && len(b) <= decoded && utf8.Valid(b) && strings.IndexFunc(string(b), unicode.IsControl) == -1
}

func parseProgramStatus(s string) (ProgramStatusRecord, bool) {
	var r ProgramStatusRecord
	if len(s)+9 > 4096 {
		return r, false
	}
	params := map[string]string{}
	for _, field := range strings.Split(s, ":") {
		key, value, ok := strings.Cut(field, "=")
		key, value = strings.TrimSpace(key), strings.TrimSpace(value)
		if !ok || key == "" || strings.IndexFunc(key, func(c rune) bool { return c < 'a' || c > 'z' }) >= 0 {
			continue
		}
		if len(key) > 16 {
			return r, false
		}
		if strings.IndexFunc(value, func(c rune) bool {
			return !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || strings.ContainsRune("_.,+/=-", c))
		}) == -1 {
			params[key] = value
		} else if key == "id" {
			return r, false
		}
	}
	r.ID, r.State = params["id"], params["state"]
	if _, set := params["id"]; set && !statusID(r.ID) {
		return r, false
	}
	switch r.State {
	case "idle", "working", "done", "blocked", "error", "clear":
	default:
		return r, false
	}
	if app := params["app"]; statusSegment(app) {
		r.App = app
	} else if len(app) > 32 {
		return r, false
	}
	if r.State == "blocked" {
		switch kind := params["kind"]; kind {
		case "permission", "question", "auth":
			r.Kind = kind
		}
	}
	if r.inProgress() {
		if progress, err := strconv.Atoi(params["progress"]); err == nil && progress >= 0 && progress <= 100 {
			r.Progress = &progress
		}
	}
	var ok bool
	if r.Title, ok = statusText(params["title"], 256, 192); !ok {
		return r, false
	}
	r.Message, ok = statusText(params["msg"], 2732, 2048)
	return r, ok
}

func (r ProgramStatusRecord) inProgress() bool {
	return r.State == "working" || r.State == "blocked"
}

func (s *ProgramStatusStore) Apply(report string, now time.Time, owner *ProcessRef, emit func(string, any)) bool {
	r, ok := parseProgramStatus(report)
	if !ok {
		return false
	}
	if r.State == "clear" {
		s.Clear(r.ID, "clear", emit)
		return false
	}
	if *s == nil {
		*s = make(ProgramStatusStore)
	}
	store := *s
	if _, exists := store[r.ID]; !exists && len(store) >= 64 {
		var oldest ProgramStatusRecord
		first := true
		for _, current := range store {
			if first || current.UpdatedAt.Before(oldest.UpdatedAt) || current.UpdatedAt.Equal(oldest.UpdatedAt) && current.ID < oldest.ID {
				oldest, first = current, false
			}
		}
		delete(store, oldest.ID)
		emit("program_status_removed", ProgramStatusRemoved{IDs: []string{oldest.ID}, Reason: "evicted"})
	}
	r.UpdatedAt = now.UTC()
	r.Owner = owner
	store[r.ID] = r
	r.EffectiveApp = store.effectiveApp(r.ID)
	emit("program_status_changed", ProgramStatusChanged{ID: r.ID, Record: r, Reason: "report"})
	return r.inProgress()
}

func (s ProgramStatusStore) Clear(id, reason string, emit func(string, any)) {
	s.remove(reason, emit, func(r ProgramStatusRecord) bool {
		return id == "" || r.ID == id || strings.HasPrefix(r.ID, id+"/")
	})
}

func (s ProgramStatusStore) RemoveInProgress(reason string, emit func(string, any)) {
	s.remove(reason, emit, ProgramStatusRecord.inProgress)
}

func (s ProgramStatusStore) ForegroundChanged(owner *ProcessRef, emit func(string, any)) {
	s.remove("foreground", emit, func(r ProgramStatusRecord) bool {
		return r.inProgress() && r.Owner != nil && (owner == nil || *r.Owner != *owner)
	})
}

func (s ProgramStatusStore) remove(reason string, emit func(string, any), match func(ProgramStatusRecord) bool) {
	var ids []string
	for id, r := range s {
		if match(r) {
			delete(s, id)
			ids = append(ids, id)
		}
	}
	if len(ids) != 0 && emit != nil {
		slices.Sort(ids)
		emit("program_status_removed", ProgramStatusRemoved{IDs: ids, Reason: reason})
	}
}

func (s ProgramStatusStore) effectiveApp(id string) string {
	for {
		if app := s[id].App; app != "" || id == "" {
			return app
		}
		i := strings.LastIndexByte(id, '/')
		id = id[:max(0, i)]
	}
}

func (s ProgramStatusStore) Records() ProgramStatusResp {
	records := make([]ProgramStatusRecord, 0, len(s))
	for _, r := range s {
		r.EffectiveApp = s.effectiveApp(r.ID)
		records = append(records, r)
	}
	slices.SortFunc(records, func(a, b ProgramStatusRecord) int { return cmp.Compare(a.ID, b.ID) })
	return ProgramStatusResp{Records: records}
}
