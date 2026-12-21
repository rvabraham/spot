package cli

import (
	"errors"
	"strings"
)

type cpOperand struct {
	remote bool
	host   string
	path   string
}

func parseCpOperand(arg string, knownHost func(string) bool) cpOperand {
	if path, ok := strings.CutPrefix(arg, ":"); ok {
		return cpOperand{remote: true, path: path}
	}
	if host, path, ok := strings.Cut(arg, ":"); ok && len(host) > 1 &&
		!strings.ContainsAny(host, "/\\") && knownHost(host) {
		return cpOperand{remote: true, host: host, path: path}
	}
	return cpOperand{path: arg}
}

// ? The fixture rejects mixed and multi-root sources rather than grouping them by host.
func parseCpOperands(args []string, knownHost func(string) bool) ([]cpOperand, cpOperand, error) {
	if len(args) < 2 {
		return nil, cpOperand{}, errors.New("give at least one source and a destination")
	}
	dst := parseCpOperand(args[len(args)-1], knownHost)
	src := make([]cpOperand, 0, len(args)-1)
	for _, arg := range args[:len(args)-1] {
		file := parseCpOperand(arg, knownHost)
		if file.remote && dst.remote {
			return nil, cpOperand{}, errors.New("the sources and the destination are all on a server; spot cp copies between this machine and one server")
		}
		if !file.remote && !dst.remote {
			return nil, cpOperand{}, errors.New("nothing here is on a server; write a server's path as :path, or as label:path for a known host")
		}
		if len(src) != 0 && src[0].host != file.host {
			return nil, cpOperand{}, errors.New("sources must be on the same server")
		}
		src = append(src, file)
	}
	return src, dst, nil
}
