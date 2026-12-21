package resumestore

import (
	"cmp"
	"slices"
	"time"
)

type Record struct {
	PID     int
	Start   string
	At      time.Time
	Command []string
	Dir     string
	seq     uint64
}

type Store struct {
	records  []Record
	seq      uint64
	detected Record
}

func (s *Store) Detect(next Record) bool {
	if sameDetection(s.detected, next) {
		return false
	}
	next.Command = slices.Clone(next.Command)
	s.detected = next
	return true
}

func sameDetection(a, b Record) bool {
	return a.PID == b.PID && a.Start == b.Start && a.Dir == b.Dir && slices.Equal(a.Command, b.Command)
}

func (s *Store) Detected() (Record, bool) {
	record := s.detected
	if record.PID == 0 {
		return Record{}, false
	}
	if _, reported := s.Pick(record.PID, record.Start); reported {
		return Record{}, false
	}
	record.Command = slices.Clone(record.Command)
	return record, true
}

func (s *Store) Apply(record Record) bool {
	for _, old := range s.records {
		if old.PID == record.PID && old.Start == record.Start && (record.At.Before(old.At) ||
			record.At.Equal(old.At) && record.Dir == old.Dir && slices.Equal(record.Command, old.Command)) {
			return false
		}
	}
	if len(record.Command) == 0 && !slices.ContainsFunc(s.records, func(old Record) bool {
		return old.PID == record.PID && old.Start == record.Start && len(old.Command) != 0
	}) {
		return false
	}
	s.records = slices.DeleteFunc(s.records, func(old Record) bool { return old.PID == record.PID })
	record.Command = slices.Clone(record.Command)
	s.seq++
	record.seq = s.seq
	s.records = append(s.records, record)
	slices.SortStableFunc(s.records, newestFirst)
	s.records = s.records[:min(len(s.records), 32)]
	return true
}

func newestFirst(a, b Record) int {
	if byTime := b.At.Compare(a.At); byTime != 0 {
		return byTime
	}
	return cmp.Compare(b.seq, a.seq)
}

func (s *Store) Records() []Record {
	out := make([]Record, 0, len(s.records))
	for _, record := range s.records {
		if len(record.Command) != 0 {
			record.Command = slices.Clone(record.Command)
			out = append(out, record)
		}
	}
	return out
}

func (s *Store) CheckOwners(start func(int) string) bool {
	before := len(s.records)
	s.records = slices.DeleteFunc(s.records, func(r Record) bool {
		return r.Start != "" && start(r.PID) != r.Start
	})
	lostDetection := s.detected.Start != "" && start(s.detected.PID) != s.detected.Start
	if lostDetection {
		s.detected = Record{}
	}
	return before != len(s.records) || lostDetection
}

func (s *Store) Pick(foreground int, start string) (Record, bool) {
	if foreground > 0 && start != "" {
		for _, record := range s.records {
			if record.PID == foreground && record.Start == start && len(record.Command) != 0 {
				record.Command = slices.Clone(record.Command)
				return record, true
			}
		}
	}
	return Record{}, false
}
