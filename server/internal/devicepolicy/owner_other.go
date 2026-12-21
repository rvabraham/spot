//go:build !unix

package devicepolicy

import "os"

func adminOwned(os.FileInfo) bool { return false }
