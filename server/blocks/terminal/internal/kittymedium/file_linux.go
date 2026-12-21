package kittymedium

import (
	"os"
	"strconv"
)

func (f file) canonicalPath() (string, error) {
	return os.Readlink("/proc/self/fd/" + strconv.FormatUint(uint64(f.Fd()), 10))
}
