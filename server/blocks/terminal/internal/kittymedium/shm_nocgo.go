//go:build (darwin && !cgo) || freebsd

package kittymedium

func openSharedMemory(name string) (file, error) { return file{}, errUnsupported }
func unlinkSharedMemory(string)                  {}
