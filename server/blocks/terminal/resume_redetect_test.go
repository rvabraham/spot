package terminal

import "testing"

func TestResumeRedetectTimerIgnoresSupersededAndStoppedCallbacks(t *testing.T) {
	var timer ResumeRedetectTimer
	defer timer.Stop()
	calls := 0
	check := func() { calls++ }
	timer.Schedule(check)
	old := timer.generation
	timer.Schedule(check)
	current := timer.generation
	timer.timer.Stop()

	timer.redetect(old, 0, check)
	if calls != 0 {
		t.Fatalf("superseded callback ran: %d", calls)
	}
	timer.redetect(current, 0, check)
	if calls != 1 || timer.timer == nil {
		t.Fatal("first callback did not request a follow-up")
	}
	timer.timer.Stop()
	timer.redetect(current, 1, check)
	if calls != 2 || timer.timer != nil {
		t.Fatal("follow-up did not run exactly once")
	}
	timer.Stop()
	timer.Schedule(check)
	timer.redetect(current, 1, check)
	if calls != 2 || timer.timer != nil {
		t.Fatal("stopped timer still accepted callbacks")
	}
}
