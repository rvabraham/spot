package treecopy

import "os"

// Windows does not support flushing directory handles through File.Sync.
func syncDirectory(*os.File) error { return nil }
