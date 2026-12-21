package persist

type streak struct {
	what     string
	failures int
	err      error
}

// arm64: 0x1010a1320.
// ? The logger and structured attributes are represented by the callback.
func (s *streak) succeed(report func(message string, failures int)) {
	if s.failures > 0 {
		report(s.what+" works again", s.failures)
	}
	s.failures = 0
	s.err = nil
}
