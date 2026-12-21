package terminal

import (
	"strconv"
	"strings"
	"time"
)

func ReportReset(status ProgramStatusStore, pwd *string, owner **ProcessRef, emit func(string, any)) {
	status.Clear("", "reset", emit)
	*pwd = ""
	*owner = nil
}

func ReportTitle(last *string, stamp **ProcessRef, title string, owner *ProcessRef, emit func(string, any)) {
	if title != *last {
		*last = title
		*stamp = owner
		emit("title_changed", TitleReply(title, owner))
	}
}

func ReportBell(emit func(string, any)) {
	emit("bell", struct{}{})
}

func ReportPwd(last *string, stamp **ProcessRef, pwd string, owner *ProcessRef, emit func(string, any)) {
	if pwd != *last {
		*last = pwd
		*stamp = owner
		payload := map[string]any{"pwd": pwd}
		if owner != nil {
			payload["owner"] = owner
		}
		emit("pwd_changed", payload)
	}
}

func ReportNotification(value string, emit func(string, any)) {
	title, body, _ := strings.Cut(value, ";")
	emit("desktop_notification", map[string]string{"title": title, "body": body})
}

func ReportProgress(active *bool, value string, emit func(string, any)) {
	state, value, _ := strings.Cut(value, ";")
	states := map[string]string{"0": "remove", "1": "set", "2": "error", "3": "indeterminate", "4": "paused"}
	if name := states[state]; name != "" {
		if name == "remove" && !*active {
			return
		}
		*active = name != "remove"
		progress, _ := strconv.Atoi(value)
		emit("progress_report", map[string]any{"state": name, "progress": min(100, max(0, progress))})
	}
}

func ReportProgramStatus(status *ProgramStatusStore, value string, owner func() *ProcessRef, emit func(string, any)) *ProcessRef {
	var ref *ProcessRef
	if owner != nil {
		ref = owner()
	}
	if status.Apply(value, time.Now(), ref, emit) {
		return ref
	}
	return nil
}

func ReportPrimaryPrompt(status ProgramStatusStore, value string, emit func(string, any)) {
	if mark, _, _ := strings.Cut(value, ";"); mark == "A" {
		status.RemoveInProgress("prompt", emit)
	}
}
