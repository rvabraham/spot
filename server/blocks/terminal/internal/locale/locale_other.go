//go:build !darwin || !cgo

package locale

func localeCandidates() []string { return nil }
