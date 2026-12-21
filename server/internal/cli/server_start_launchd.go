package cli

import (
	"context"
	"crypto/sha256"
	"encoding/xml"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"
)

func launchdServerPlist(label string, argv, env []string, logPath string) (string, error) {
	var plist strings.Builder
	plist.WriteString(xml.Header + `<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0"><dict>
`)
	escape := func(value string) error { return xml.EscapeText(&plist, []byte(value)) }
	pair := func(key, value string) error {
		fmt.Fprintf(&plist, "<key>%s</key><string>", key)
		if err := escape(value); err != nil {
			return err
		}
		plist.WriteString("</string>\n")
		return nil
	}
	if err := pair("Label", label); err != nil {
		return "", err
	}
	plist.WriteString("<key>ProgramArguments</key><array>\n")
	for _, value := range argv {
		plist.WriteString("<string>")
		if err := escape(value); err != nil {
			return "", err
		}
		plist.WriteString("</string>\n")
	}
	plist.WriteString("</array>\n<key>EnvironmentVariables</key><dict>\n")
	values := map[string]string{}
	var names []string
	for _, entry := range env {
		key, value, ok := strings.Cut(entry, "=")
		if !ok || !serverEnvName.MatchString(key) {
			continue
		}
		if _, exists := values[key]; !exists {
			names = append(names, key)
		}
		values[key] = value
	}
	slices.Sort(names)
	for _, key := range names {
		if err := pair(key, values[key]); err != nil {
			return "", err
		}
	}
	plist.WriteString("</dict>\n")
	for _, key := range []string{"StandardOutPath", "StandardErrorPath"} {
		if err := pair(key, logPath); err != nil {
			return "", err
		}
	}
	plist.WriteString("<key>RunAtLoad</key><true/>\n</dict></plist>\n")
	return plist.String(), nil
}

func startLaunchdServer(ctx context.Context, endpoint string, argv, env []string, logPath string) (func() int, <-chan error, func(), error) {
	hash := sha256.Sum256([]byte(endpoint))
	label := fmt.Sprintf("com.rvabraham.spot.server.%x", hash[:8])
	domain := "gui/" + strconv.Itoa(os.Getuid())
	target := domain + "/" + label
	launchctl := func(ctx context.Context, args ...string) ([]byte, error) {
		return exec.CommandContext(ctx, "/bin/launchctl", args...).CombinedOutput()
	}
	stop := func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_, _ = launchctl(ctx, "bootout", target)
	}
	pid := func() int {
		out, err := launchctl(ctx, "print", target)
		if err == nil {
			for _, line := range strings.Split(string(out), "\n") {
				if value, ok := strings.CutPrefix(strings.TrimSpace(line), "pid = "); ok {
					n, _ := strconv.Atoi(value)
					return n
				}
			}
		}
		return 0
	}
	// launchctl supplies the session environment. Copy only PATH and explicit overrides.
	plist, err := launchdServerPlist(label, argv, env, logPath)
	if err != nil {
		return nil, nil, nil, err
	}
	stage, err := os.MkdirTemp("", "spot-launchd-*")
	if err != nil {
		return nil, nil, nil, err
	}
	defer os.RemoveAll(stage)
	path := filepath.Join(stage, label+".plist")
	if err := os.WriteFile(path, []byte(plist), 0600); err != nil {
		return nil, nil, nil, err
	}
	if _, err := launchctl(ctx, "print", target); err == nil && pid() == 0 {
		stop()
	}
	if out, err := launchctl(ctx, "bootstrap", domain, path); err != nil {
		return nil, nil, nil, fmt.Errorf("starting the server with launchd: %w: %s", err, strings.TrimSpace(string(out)))
	}
	return pid, nil, stop, nil
}
