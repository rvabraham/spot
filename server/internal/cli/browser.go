package cli

import (
	"context"
	"errors"
	"net/url"
	"os"
	"os/exec"
	"runtime"
	"strings"
)

func openURL(ctx context.Context, address string) error {
	var failures []error
	for _, args := range urlOpenCommands(address, os.Getenv("BROWSER"), runtime.GOOS) {
		if err := exec.CommandContext(ctx, args[0], args[1:]...).Run(); err == nil {
			return nil
		} else {
			failures = append(failures, err)
		}
	}
	if len(failures) == 0 {
		return errors.New("no URL opener for this platform")
	}
	return errors.Join(failures...)
}

// ? BROWSER supports whitespace-separated arguments, not shell syntax.
func urlOpenCommands(address, browser, platform string) [][]string {
	var commands [][]string
	u, err := url.Parse(address)
	if err == nil && (u.Scheme == "http" || u.Scheme == "https") {
		for _, entry := range strings.Split(browser, ":") {
			args := strings.Fields(entry)
			if len(args) == 0 {
				continue
			}
			substituted := false
			for i, arg := range args {
				if strings.Contains(arg, "%s") {
					args[i] = strings.ReplaceAll(arg, "%s", address)
					substituted = true
				}
			}
			if !substituted {
				args = append(args, address)
			}
			commands = append(commands, args)
		}
	}
	switch platform {
	case "darwin":
		return append(commands, []string{"open", address})
	case "linux", "freebsd":
		return append(commands, []string{"xdg-open", address})
	}
	return commands
}
