package cli

import (
	"errors"
	"io"
	"math"
	"os"
	"strconv"
	"strings"
)

type logSize int64

func (s *logSize) Set(text string) error {
	for _, unit := range []struct {
		suffix string
		scale  int64
	}{{"GiB", 1 << 30}, {"MiB", 1 << 20}, {"KiB", 1 << 10}, {"B", 1}, {"", 1}} {
		if n, ok := strings.CutSuffix(text, unit.suffix); ok {
			value, err := strconv.ParseInt(n, 10, 64)
			if err != nil || value < 0 || value > math.MaxInt64/unit.scale {
				break
			}
			*s = logSize(value * unit.scale)
			return nil
		}
	}
	return errors.New("invalid log size (use bytes, KiB, MiB or GiB)")
}

func (s *logSize) String() string { return strconv.FormatInt(int64(*s), 10) }
func (*logSize) Type() string     { return "size" }

type cappedLog struct {
	file *os.File
	max  int64
}

func limitLog(out io.Writer, max logSize) io.Writer {
	f, ok := out.(*os.File)
	if !ok || max <= 0 {
		return out
	}
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() {
		return out
	}
	return cappedLog{f, int64(max)}
}

func (l cappedLog) Write(p []byte) (int, error) {
	info, err := l.file.Stat()
	if err != nil {
		return 0, err
	}
	if int64(len(p)) > l.max {
		return len(p), nil
	}
	if info.Size() > l.max-int64(len(p)) {
		if err := l.file.Truncate(0); err != nil {
			return 0, err
		}
		if _, err := l.file.Seek(0, io.SeekStart); err != nil {
			return 0, err
		}
	}
	return l.file.Write(p)
}
