//go:build !darwin || !cgo

package portscan

import "context"

func Supported() bool { return false }

type scanner struct{}

func (*scanner) scan(_ context.Context, targets []Target) []Result {
	return make([]Result, len(targets))
}
