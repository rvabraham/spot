package cli

import (
	"context"
	"crypto/sha256"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
)

func serverJobLabel(socket string) string {
	address := (&url.URL{Scheme: "unix", Path: socket}).String()
	return fmt.Sprintf("io.github.rvabraham.spot.server.%x", sha256.Sum256([]byte(address)))
}

func serverJobDomain() string { return fmt.Sprintf("gui/%d", os.Getuid()) }

func launchctl(ctx context.Context, args ...string) ([]byte, error) {
	out, err := exec.CommandContext(ctx, "/bin/launchctl", args...).CombinedOutput()
	if err != nil {
		return out, fmt.Errorf("launchctl %s: %w: %s", args[0], err, strings.TrimSpace(string(out)))
	}
	return out, nil
}

func unloadServerJob(ctx context.Context, socket string) error {
	target := serverJobDomain() + "/" + serverJobLabel(socket)
	if _, err := launchctl(ctx, "print", target); err != nil {
		return nil
	}
	_, err := launchctl(ctx, "bootout", target)
	return err
}

func launchServer(ctx context.Context, socket string, opts serverStartOptions, stdin io.Reader) (startedServer, error) {
	executable, err := os.Executable()
	if err != nil {
		return startedServer{}, err
	}
	if !serverInAppBundle(executable) {
		return launchDetachedServer(socket, opts, stdin)
	}
	if _, err := launchctl(ctx, "print", serverJobDomain()); err != nil {
		return startedServer{}, err
	}
	logPath := serverLogPath(opts.stateDir, socket)
	log, err := prepareServerLog(logPath)
	if err != nil {
		return startedServer{}, err
	}
	if err := log.Close(); err != nil {
		return startedServer{}, err
	}
	keyPath := ""
	cleanup := func() {
		if keyPath != "" {
			_ = os.Remove(keyPath)
		}
	}
	if opts.listeners.tailscale && opts.listeners.tailscaleKey == "-" {
		key, err := readTailscaleAuthKey(stdin, "-")
		if err != nil {
			return startedServer{}, err
		}
		f, err := os.CreateTemp(filepath.Dir(logPath), ".enrollment-*")
		if err != nil {
			return startedServer{}, err
		}
		keyPath = f.Name()
		_, err = f.WriteString(key)
		if err := errors.Join(err, f.Close()); err != nil {
			cleanup()
			return startedServer{}, err
		}
		opts.listeners.tailscaleKey = keyPath
	} else if key := opts.listeners.tailscaleKey; key != "" && !filepath.IsAbs(key) {
		opts.listeners.tailscaleKey, err = filepath.Abs(key)
		if err != nil {
			return startedServer{}, err
		}
	}
	job, err := startLaunchdJob(ctx, socket, opts, logPath)
	if err != nil {
		cleanup()
		return startedServer{}, err
	}
	job.cleanup = cleanup
	return job, nil
}

func serverInAppBundle(executable string) bool {
	resolved, err := filepath.EvalSymlinks(executable)
	if err != nil {
		return false
	}
	path, err := filepath.Abs(resolved)
	return err == nil && strings.Contains(path, ".app/Contents/MacOS/")
}

func startLaunchdJob(ctx context.Context, socket string, opts serverStartOptions, logPath string) (startedServer, error) {
	child, err := serverCommand(socket, opts)
	if err != nil {
		return startedServer{}, err
	}
	cwd, err := os.Getwd()
	if err != nil {
		return startedServer{}, err
	}
	env := make(map[string]string)
	for _, name := range []string{"PATH", "XDG_CONFIG_HOME", "XDG_STATE_HOME", "SPOT_CONFIG", "SSH_AUTH_SOCK", "SSL_CERT_FILE", "SSL_CERT_DIR", "GODEBUG", "TS_DEBUG_ACME_DIRECTORY_URL"} {
		if value, ok := os.LookupEnv(name); ok {
			env[name] = value
		}
	}
	for _, entry := range child.Env {
		name, value, _ := strings.Cut(entry, "=")
		env[name] = value
	}
	label := serverJobLabel(socket)
	file, err := os.CreateTemp(filepath.Dir(logPath), ".launchd-*.plist")
	if err != nil {
		return startedServer{}, err
	}
	defer os.Remove(file.Name())
	_, err = io.WriteString(file, serverJobPlist(label, child.Args, cwd, logPath, env))
	if err := errors.Join(err, file.Close()); err != nil {
		return startedServer{}, err
	}
	target := serverJobDomain() + "/" + label
	if err := unloadServerJob(ctx, socket); err != nil {
		return startedServer{}, err
	}
	if _, err := launchctl(ctx, "bootstrap", serverJobDomain(), file.Name()); err != nil {
		return startedServer{}, err
	}
	stop := func() { _, _ = launchctl(context.WithoutCancel(ctx), "bootout", target) }
	if _, err := launchctl(ctx, "kickstart", target); err != nil {
		stop()
		return startedServer{}, err
	}
	return startedServer{
		matchesPID: func(pid int) bool {
			out, err := launchctl(ctx, "print", target)
			if err != nil {
				return false
			}
			for _, line := range strings.Split(string(out), "\n") {
				if strings.TrimSpace(line) == "pid = "+strconv.Itoa(pid) {
					return pid > 0
				}
			}
			return false
		},
		stop: stop,
	}, nil
}

func serverJobPlist(label string, args []string, cwd, logPath string, env map[string]string) string {
	var b strings.Builder
	b.WriteString(xml.Header + `<plist version="1.0"><dict>`)
	write := func(tag, value string) {
		fmt.Fprintf(&b, "<%s>", tag)
		_ = xml.EscapeText(&b, []byte(value))
		fmt.Fprintf(&b, "</%s>", tag)
	}
	field := func(key, value string) {
		write("key", key)
		write("string", value)
	}
	field("Label", label)
	write("key", "ProgramArguments")
	b.WriteString("<array>")
	for _, arg := range args {
		write("string", arg)
	}
	b.WriteString("</array>")
	field("WorkingDirectory", cwd)
	field("StandardOutPath", logPath)
	field("StandardErrorPath", logPath)
	write("key", "EnvironmentVariables")
	b.WriteString("<dict>")
	names := make([]string, 0, len(env))
	for name := range env {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		field(name, env[name])
	}
	b.WriteString("</dict>")
	write("key", "AbandonProcessGroup")
	b.WriteString("<true/>")
	field("ProcessType", "Interactive")
	b.WriteString("</dict></plist>")
	return b.String()
}
