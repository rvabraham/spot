//go:build unix

package devicepolicy

import (
	"os"
	"syscall"
)

func adminOwned(info os.FileInfo) bool {
	st, ok := info.Sys().(*syscall.Stat_t)
	return ok && st.Uid == 0 && info.Mode().Perm()&0022 == 0
}
