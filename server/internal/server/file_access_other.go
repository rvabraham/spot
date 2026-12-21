//go:build !unix

package server

import "os"

func openAccessProbe(path string) (*os.File, error) { return os.Open(path) }
