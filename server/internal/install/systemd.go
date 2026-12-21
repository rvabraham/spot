package install

import (
	"context"
	_ "embed"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
)

//go:embed personal.service
var personalService string

//go:embed personal.socket
var personalSocket string

func userSystemctl(ctx context.Context, args ...string) error {
	cmd := exec.CommandContext(ctx, "systemctl", append([]string{"--user"}, args...)...)
	output, err := cmd.CombinedOutput()
	if err != nil {
		return fmt.Errorf("systemctl --user %s: %w: %s", strings.Join(args, " "), err, strings.TrimSpace(string(output)))
	}
	return nil
}

func personalUnitDir() (string, error) {
	config, err := os.UserConfigDir()
	if err != nil {
		return "", err
	}
	if !filepath.IsAbs(config) {
		return "", fmt.Errorf("systemd user configuration path is not absolute: %q", config)
	}
	return filepath.Join(config, "systemd", "user"), nil
}

func InstallSystemdUser(ctx context.Context, sessionOnly bool) (Result, error) {
	result := Result{Manager: "systemd"}
	if err := userSystemctl(ctx, "show-environment"); err != nil {
		return result, fmt.Errorf("cannot reach systemd's user manager for your account: %w", err)
	}
	executable, err := os.Executable()
	if err != nil {
		return result, err
	}
	dir, err := personalUnitDir()
	if err != nil {
		return result, err
	}
	result.UnitDir, result.Executable = dir, executable
	result.Units = "written"
	if executable == "/usr/bin/spot" {
		_, packaged := os.Stat("/usr/lib/systemd/user/spot.socket")
		_, localService := os.Lstat(filepath.Join(dir, "spot.service"))
		_, localSocket := os.Lstat(filepath.Join(dir, "spot.socket"))
		if packaged == nil && os.IsNotExist(localService) && os.IsNotExist(localSocket) {
			result.UnitDir, result.Units = "/usr/lib/systemd/user", "package"
		}
	}
	if result.Units == "written" {
		if err := os.MkdirAll(dir, 0700); err != nil {
			return result, err
		}
		arg := strconv.Quote(strings.NewReplacer("%", "%%", "$", "$$").Replace(executable))
		for _, file := range []struct{ name, contents string }{
			{"spot.service", strings.ReplaceAll(personalService, "@SPOT_EXECUTABLE@", arg)},
			{"spot.socket", personalSocket},
		} {
			path := filepath.Join(dir, file.name)
			if current, err := os.ReadFile(path); err == nil && string(current) == file.contents {
				continue
			}
			if err := os.WriteFile(path, []byte(file.contents), 0644); err != nil {
				return result, err
			}
			result.Written = append(result.Written, path)
		}
	}
	if err := userSystemctl(ctx, "daemon-reload"); err != nil {
		return result, err
	}
	if err := userSystemctl(ctx, "enable", "--now", "spot.socket"); err != nil {
		return result, err
	}
	result.Socket = "started"
	if sessionOnly {
		result.Linger = "skipped"
		return result, nil
	}
	uid := strconv.Itoa(os.Getuid())
	linger, _ := exec.CommandContext(ctx, "loginctl", "show-user", uid, "-p", "Linger", "--value").Output()
	if strings.TrimSpace(string(linger)) == "yes" {
		result.Linger = "already_on"
	} else {
		cmd := exec.CommandContext(ctx, "loginctl", "enable-linger", uid)
		if output, err := cmd.CombinedOutput(); err != nil {
			result.Linger, result.LingerReason = "failed", strings.TrimSpace(string(output))
		} else {
			result.Linger = "on"
		}
	}
	return result, nil
}

func RemoveSystemdUser(ctx context.Context) (RemoveResult, error) {
	result := RemoveResult{Manager: "systemd"}
	dir, err := personalUnitDir()
	if err != nil {
		return result, err
	}
	if err := userSystemctl(ctx, "disable", "--now", "spot.socket", "spot.service"); err != nil {
		return result, err
	}
	result.Disabled = true
	for _, name := range []string{"spot.socket", "spot.service"} {
		path := filepath.Join(dir, name)
		if err := os.Remove(path); err == nil {
			result.Removed = append(result.Removed, path)
		} else if !os.IsNotExist(err) {
			return result, err
		}
	}
	return result, userSystemctl(ctx, "daemon-reload")
}
