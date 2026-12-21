package terminal

import (
	"bytes"
	"io"
	"os"
	"runtime"
	"strconv"
	"strings"
)

func splitProcessArgs(data []byte, count int) []string {
	var args []string
	for len(data) != 0 && (count < 0 || len(args) < count) {
		arg, rest, ok := bytes.Cut(data, []byte{0})
		if !ok {
			return nil
		}
		args = append(args, string(arg))
		data = rest
	}
	if count >= 0 && len(args) != count {
		return nil
	}
	return args
}

func (p ProcessInfo) resumeArgs() []string {
	if p.start == "" || p.verifiedExecutable == "" || p.start != processStart(p.PID) {
		return nil
	}
	var args []string
	switch runtime.GOOS {
	case "darwin":
		args = darwinProcessArgs(p.PID)
	case "linux":
		f, err := os.Open("/proc/" + strconv.Itoa(p.PID) + "/cmdline")
		if err != nil {
			return nil
		}
		defer f.Close()
		data, err := io.ReadAll(io.LimitReader(f, 1<<20))
		if err == nil && len(data) < 1<<20 {
			args = splitProcessArgs(data, -1)
		}
	}
	if p.start != processStart(p.PID) {
		return nil
	}
	return args
}

func processStart(pid int) string {
	if pid <= 0 {
		return ""
	}
	switch runtime.GOOS {
	case "darwin":
		return darwinProcessStart(pid)
	case "linux":
		data, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/stat")
		if err != nil {
			return ""
		}
		line := string(data)
		end := strings.LastIndex(line, ")")
		if end < 0 {
			return ""
		}
		fields := strings.Fields(line[end+1:])
		if len(fields) <= 19 || fields[0] == "Z" {
			return ""
		}
		if ticks, err := strconv.ParseUint(fields[19], 10, 64); err == nil && ticks != 0 {
			return fields[19]
		}
	}
	return ""
}
