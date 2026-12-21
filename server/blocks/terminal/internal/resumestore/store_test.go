package resumestore

import (
	"testing"
	"time"
)

func TestOwnerIdentityAndDetectionPrecedence(t *testing.T) {
	var s Store
	old := Record{PID: 12, Start: "old", At: time.Now(), Command: []string{"one"}}
	s.Apply(old)
	if _, ok := s.Pick(12, "new"); ok {
		t.Fatal("picked a report from a reused PID")
	}
	if !s.CheckOwners(func(int) string { return "new" }) || len(s.Records()) != 0 {
		t.Fatal("stale owner remained")
	}
	next := Record{PID: 12, Start: "new", At: old.At, Command: []string{"two"}}
	if !s.Detect(next) || s.Detect(next) {
		t.Fatal("identical detections should not change the store")
	}
	if _, ok := s.Detected(); !ok {
		t.Fatal("detected command not stored")
	}
	s.Apply(next)
	if _, ok := s.Detected(); ok {
		t.Fatal("detected command displaced signed report")
	}
}
