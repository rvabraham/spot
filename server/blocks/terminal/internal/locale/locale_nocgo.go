//go:build !(darwin || linux || freebsd) || !cgo

package locale

func probeLocale(_, _ string) bool { return true }
