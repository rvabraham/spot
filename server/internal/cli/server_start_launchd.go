package cli

import (
	"context"
	"crypto/sha256"
	"encoding/xml"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/rvabraham/spot/server/internal/localendpoint"
)

func launchdServerPlist(label string, argv, env []string, logPath, workDir string) (string, error) {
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
	for _, field := range [][2]string{{"StandardOutPath", logPath}, {"StandardErrorPath", logPath}, {"WorkingDirectory", workDir}, {"ProcessType", "Interactive"}} {
		if err := pair(field[0], field[1]); err != nil {
			return "", err
		}
	}
	plist.WriteString("<key>AbandonProcessGroup</key><true/>\n</dict></plist>\n")
	return plist.String(), nil
}

func launchdServerLabel(endpoint string) string {
	return fmt.Sprintf("com.rvabraham.spot.server.%x", sha256.Sum256([]byte(endpoint)))
}

func launchdServerTarget(endpoint string) string {
	return "gui/" + strconv.Itoa(os.Getuid()) + "/" + launchdServerLabel(endpoint)
}

func launchctl(ctx context.Context, args ...string) ([]byte, error) {
	return exec.CommandContext(ctx, "/bin/launchctl", args...).CombinedOutput()
}

func removeStoppedLaunchdServer(ctx context.Context, endpoint string) error {
	target := launchdServerTarget(endpoint)
	for {
		out, err := launchctl(ctx, "print", target)
		if err != nil {
			return ctx.Err()
		}
		if !strings.Contains(string(out), "\n\tstate = running\n") {
			if out, err = launchctl(ctx, "bootout", target); err != nil {
				return fmt.Errorf("unloading the server from launchd: %w: %s", err, strings.TrimSpace(string(out)))
			}
			return nil
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(10 * time.Millisecond):
		}
	}
}

func inspectServerSocket(path string) (os.FileInfo, error) {
	info, err := os.Lstat(path)
	if err == nil && info.Mode()&os.ModeSocket == 0 {
		return nil, fmt.Errorf("Error: refusing to replace non-socket path %s", path)
	}
	return info, err
}

func removeStaleServerSocket(ctx context.Context, endpoint localendpoint.Endpoint) error {
	info, err := inspectServerSocket(endpoint.Address)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	conn, err := endpoint.Dial(ctx)
	if err == nil {
		_ = conn.Close()
		return fmt.Errorf("another server is already listening at %s", endpoint)
	}
	if !errors.Is(err, syscall.ECONNREFUSED) {
		return err
	}
	current, err := os.Lstat(endpoint.Address)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if !os.SameFile(info, current) {
		return fmt.Errorf("server socket changed during startup: %s", endpoint.Address)
	}
	return os.Remove(endpoint.Address)
}

func startLaunchdServer(ctx context.Context, endpoint localendpoint.Endpoint, argv, env []string, logPath, stateDir string) (func() int, <-chan error, func(), error) {
	label := launchdServerLabel(endpoint.String())
	domain := "gui/" + strconv.Itoa(os.Getuid())
	target := launchdServerTarget(endpoint.String())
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
	workDir, err := os.Getwd()
	if err != nil {
		return nil, nil, nil, err
	}
	plist, err := launchdServerPlist(label, argv, env, logPath, workDir)
	if err != nil {
		return nil, nil, nil, err
	}
	path := filepath.Join(stateDir, label+".plist")
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return nil, nil, nil, err
	}
	defer os.Remove(path)
	_, err = f.WriteString(plist)
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return nil, nil, nil, err
	}
	if _, err := launchctl(ctx, "print", target); err == nil && pid() == 0 {
		stop()
	}
	if out, err := launchctl(ctx, "bootstrap", domain, path); err != nil {
		return nil, nil, nil, fmt.Errorf("starting the server with launchd: %w: %s", err, strings.TrimSpace(string(out)))
	}
	if err := removeStaleServerSocket(ctx, endpoint); err != nil {
		stop()
		return nil, nil, nil, err
	}
	if out, err := launchctl(ctx, "kickstart", target); err != nil {
		stop()
		return nil, nil, nil, fmt.Errorf("starting the server with launchd: %w: %s", err, strings.TrimSpace(string(out)))
	}
	return pid, nil, stop, nil
}
