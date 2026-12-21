package install

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
)

const managedUnit = "# spot server install wrote this file\n"

var userUnits = []string{"spot.service", "spot.socket"}

func unitContents(executable string) []string {
	executable = strings.ReplaceAll(executable, "%", "%%")
	return []string{
		managedUnit + `[Unit]
Description=Spot Personal Server

[Service]
Type=notify
NotifyAccess=main
Environment=GODEBUG=
ExecStart=:` + strconv.Quote(executable) + ` server run --log-format text
Restart=on-failure
RestartSec=5s
KillMode=mixed
OOMPolicy=continue
OOMScoreAdjust=0
Delegate=yes
DelegateSubgroup=server
Environment=SPOT_CGROUP_DELEGATED=1

[Install]
WantedBy=default.target
`,
		managedUnit + `[Unit]
Description=Spot Personal Server Socket

[Socket]
ListenStream=%t/spot/server.sock
SocketMode=0600
DirectoryMode=0700
RemoveOnStop=yes

[Install]
WantedBy=sockets.target
`,
	}
}

type userUnitsManager struct {
	dir string
	log io.Writer
	run func(context.Context, string, ...string) ([]byte, error)
}

func newUserUnitsManager(log io.Writer) (userUnitsManager, error) {
	dir, err := os.UserConfigDir()
	return userUnitsManager{
		dir: filepath.Join(dir, "systemd", "user"),
		log: log,
		run: func(ctx context.Context, name string, args ...string) ([]byte, error) {
			return exec.CommandContext(ctx, name, args...).CombinedOutput()
		},
	}, err
}

func (m userUnitsManager) userctl(ctx context.Context, args ...string) ([]byte, error) {
	return m.run(ctx, "systemctl", append([]string{"--user"}, args...)...)
}

func (m userUnitsManager) change(ctx context.Context, args ...string) error {
	fmt.Fprintln(m.log, "+ systemctl --user", strings.Join(args, " "))
	out, err := m.userctl(ctx, args...)
	if err != nil {
		return fmt.Errorf("systemctl --user %s: %w: %s", strings.Join(args, " "), err, bytes.TrimSpace(out))
	}
	return nil
}

func (m userUnitsManager) checkManager(ctx context.Context, action string) error {
	out, err := m.userctl(ctx, "show-environment")
	if err != nil {
		detail := strings.TrimSpace(string(out))
		if detail == "" {
			detail = err.Error()
		}
		return fmt.Errorf("spot server %s needs systemd's user manager for your account, but it could not be reached (%s)", action, detail)
	}
	return nil
}

func (m userUnitsManager) ownedUnits() (map[string][]byte, error) {
	result := make(map[string][]byte)
	for _, name := range userUnits {
		path := filepath.Join(m.dir, name)
		info, err := os.Lstat(path)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return nil, err
		}
		if info.Mode().IsRegular() {
			content, err := os.ReadFile(path)
			if err != nil {
				return nil, err
			}
			if bytes.HasPrefix(content, []byte(managedUnit)) {
				result[name] = content
				continue
			}
		}
		return nil, fmt.Errorf("%s was not written by spot server install; nothing was changed", path)
	}
	return result, nil
}

func (m userUnitsManager) linger(ctx context.Context) bool {
	out, err := m.run(ctx, "loginctl", "show-user", strconv.Itoa(os.Getuid()), "--property=Linger", "--value")
	return err == nil && strings.TrimSpace(string(out)) == "yes"
}

func InstallSystemdUser(ctx context.Context, noLinger bool, log io.Writer) (Result, error) {
	m, err := newUserUnitsManager(log)
	if err != nil {
		return Result{}, err
	}
	executable, err := os.Executable()
	if err != nil {
		return Result{}, err
	}
	return m.install(ctx, executable, noLinger)
}

func (m userUnitsManager) install(ctx context.Context, executable string, noLinger bool) (Result, error) {
	result := Result{Units: "written", UnitDir: m.dir, Executable: executable}
	if err := m.checkManager(ctx, "install"); err != nil {
		return result, err
	}
	owned, err := m.ownedUnits()
	if err != nil {
		return result, err
	}
	if err := os.MkdirAll(m.dir, 0755); err != nil {
		return result, err
	}
	contents := unitContents(executable)
	for i, name := range userUnits {
		if string(owned[name]) == contents[i] {
			continue
		}
		path := filepath.Join(m.dir, name)
		fmt.Fprintln(m.log, "+ write", path)
		if err := os.WriteFile(path, []byte(contents[i]), 0644); err != nil {
			return result, err
		}
		result.Written = append(result.Written, path)
	}
	if len(result.Written) != 0 {
		if err := m.change(ctx, "daemon-reload"); err != nil {
			return result, err
		}
	}
	if err := m.change(ctx, "enable", "--now", "spot.socket"); err != nil {
		return result, err
	}
	result.Socket = "started"
	if m.linger(ctx) {
		result.Linger = "already_on"
	} else if noLinger {
		result.Linger = "skipped"
	} else {
		fmt.Fprintln(m.log, "+ loginctl enable-linger")
		out, err := m.run(ctx, "loginctl", "enable-linger")
		if err == nil {
			result.Linger = "enabled"
		} else {
			result.Linger = "failed"
			result.LingerReason = strings.TrimSpace(string(out))
			if result.LingerReason == "" {
				result.LingerReason = err.Error()
			}
		}
	}
	return result, nil
}

func UninstallSystemdUser(ctx context.Context, log io.Writer) (RemoveResult, error) {
	m, err := newUserUnitsManager(log)
	if err != nil {
		return RemoveResult{}, err
	}
	return m.uninstall(ctx)
}

func (m userUnitsManager) uninstall(ctx context.Context) (RemoveResult, error) {
	if err := m.checkManager(ctx, "uninstall"); err != nil {
		return RemoveResult{}, err
	}
	owned, err := m.ownedUnits()
	if err != nil {
		return RemoveResult{}, err
	}
	result := RemoveResult{LingerOn: m.linger(ctx)}
	if len(owned) == 0 {
		return result, nil
	}
	var loaded []string
	for _, name := range []string{"spot.socket", "spot.service"} {
		if _, err := m.userctl(ctx, "cat", name); err == nil {
			loaded = append(loaded, name)
		}
	}
	if len(loaded) != 0 {
		if err := m.change(ctx, append([]string{"disable", "--now"}, loaded...)...); err != nil {
			return result, err
		}
		result.Disabled = true
	}
	for _, name := range userUnits {
		if _, ok := owned[name]; !ok {
			continue
		}
		path := filepath.Join(m.dir, name)
		fmt.Fprintln(m.log, "+ rm", path)
		if err := os.Remove(path); err != nil {
			return result, err
		}
		result.Removed = append(result.Removed, path)
	}
	return result, m.change(ctx, "daemon-reload")
}
