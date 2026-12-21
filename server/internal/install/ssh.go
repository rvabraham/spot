package install

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"path"
	"strconv"
	"strings"
	"time"

	"github.com/rvabraham/spot/server/internal/sshtunnel"
)

const hostProbe = `printf "os=%s\n" "$(uname -s)"; printf "uid=%s\n" "$(id -u)"; printf "user=%s\n" "$(id -un)"; printf "sudo=%s\n" "$(command -v sudo)"; if [ -x /usr/bin/spot ]; then printf 'spot=/usr/bin/spot\n'; else printf "spot=%s\n" "$(command -v spot)"; fi; printf "systemctl=%s\n" "$(command -v systemctl)"; u="$HOME/.local/bin/spot"; [ -x "$u" ] && printf "user_spot=%s\n" "$u"; true`

type SSHRunner struct {
	SSHPath        string
	Options        []string
	ReleaseBaseURL string
	PagesBaseURL   string
	Verify         func(context.Context, string, string, bool) (*RemoteServer, error)
}

func quoteArg(arg string) string { return sshtunnel.QuoteArg(arg) }

func (r SSHRunner) command(host string, args ...string) sshtunnel.Command {
	return sshtunnel.Command{Destination: host, SSHPath: r.SSHPath, Options: r.Options, Args: args}
}

func (r SSHRunner) run(ctx context.Context, host string, input io.Reader, log io.Writer, args ...string) ([]byte, error) {
	return r.output(ctx, r.command(host, args...), input, log)
}

func (r SSHRunner) output(ctx context.Context, cmd sshtunnel.Command, input io.Reader, log io.Writer) ([]byte, error) {
	out, err := cmd.Output(ctx, input, log)
	if err != nil {
		host := cmd.Destination
		var remote *sshtunnel.RemoteError
		if errors.As(err, &remote) {
			return nil, fmt.Errorf("SSH command on %s: %w", host, &remoteCommandError{message: remoteMessage(remote), cause: err})
		}
		return nil, fmt.Errorf("SSH command on %s: %w", host, err)
	}
	return out, nil
}

type remoteCommandError struct {
	message string
	cause   error
}

func (e *remoteCommandError) Error() string { return e.message }
func (e *remoteCommandError) Unwrap() error { return e.cause }

func remoteMessage(err *sshtunnel.RemoteError) string {
	for _, line := range err.Stderr {
		if detail, ok := strings.CutPrefix(line, "Error: "); ok {
			return detail
		}
	}
	return err.Error()
}

func (r SSHRunner) Discover(ctx context.Context, host string) (HostInfo, error) {
	out, err := r.run(ctx, host, nil, nil, "sh", "-c", hostProbe)
	if err != nil {
		return HostInfo{}, err
	}
	return parseHostInfo(out)
}

func parseHostInfo(data []byte) (HostInfo, error) {
	values := make(map[string]string)
	for _, line := range strings.Split(string(data), "\n") {
		key, value, ok := strings.Cut(line, "=")
		if ok {
			values[key] = value
		}
	}
	uid, err := strconv.Atoi(values["uid"])
	if err != nil || uid < 0 {
		return HostInfo{}, errors.New("invalid SSH host UID")
	}
	return HostInfo{OS: values["os"], UID: uid, User: values["user"], Sudo: values["sudo"], Spot: values["spot"], UserSpot: values["user_spot"], Systemctl: values["systemctl"]}, nil
}

func (r SSHRunner) Install(ctx context.Context, host string, info HostInfo, method Method, channel string, script []byte, log io.Writer) (string, json.RawMessage, error) {
	switch method {
	case User:
		return r.installUser(ctx, host, channel, script, log)
	case Package:
		return r.installPackage(ctx, host, info, channel, script, log)
	default:
		return "", nil, fmt.Errorf("invalid install method %q", method)
	}
}

func (r SSHRunner) installUser(ctx context.Context, host, channel string, script []byte, log io.Writer) (string, json.RawMessage, error) {
	args := []string{"sh", "-s", "--", "--user"}
	return r.runInstaller(ctx, host, User, channel, bytes.NewReader(script), log, args)
}

func (r SSHRunner) installPackage(ctx context.Context, host string, info HostInfo, channel string, script []byte, log io.Writer) (_ string, _ json.RawMessage, err error) {
	var args []string
	if info.UID != 0 {
		if !path.IsAbs(info.Sudo) {
			return "", nil, errors.New("package install requires sudo")
		}
		args = append(args, info.Sudo, "-n", "--")
	}
	staged, err := r.copyFile(ctx, host, bytes.NewReader(script))
	if err != nil {
		return "", nil, err
	}
	defer func() {
		cleanup, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		defer cancel()
		err = errors.Join(err, r.removeStaged(cleanup, host, staged))
	}()
	return r.runInstaller(ctx, host, Package, channel, nil, log, append(args, "sh", staged, "--package"))
}

// ? Clean in-memory equivalent of the native local-file upload.
func (r SSHRunner) copyFile(ctx context.Context, host string, input io.Reader) (string, error) {
	const stage = `f=$(mktemp) || exit; if cat >"$f"; then printf "%s\n" "$f"; else rm -f -- "$f"; exit 1; fi`
	out, err := r.run(ctx, host, input, nil, "sh", "-c", stage)
	if err != nil {
		return "", err
	}
	name := strings.TrimRight(string(out), "\r\n")
	if !path.IsAbs(name) || strings.ContainsAny(name, "\r\n\x00") {
		return "", errors.New("invalid remote staging path")
	}
	return name, nil
}

func (r SSHRunner) removeStaged(ctx context.Context, host, staged string) error {
	_, err := r.run(ctx, host, nil, nil, "rm", "-f", "--", staged)
	return err
}

func (r SSHRunner) runInstaller(ctx context.Context, host string, method Method, channel string, input io.Reader, log io.Writer, args []string) (string, json.RawMessage, error) {
	if r.ReleaseBaseURL != "" {
		args = append(args, "--release-base", r.ReleaseBaseURL)
	}
	if r.PagesBaseURL != "" {
		args = append(args, "--pages-base", r.PagesBaseURL)
	}
	if channel != "" {
		args = append(args, "--channel", channel)
	}
	output, err := r.run(ctx, host, input, log, args...)
	if err != nil {
		detail := ""
		if log == nil {
			detail = sshtunnel.PrintedBlock(sshtunnel.PrintedLines(err), "  ")
		}
		return "", nil, installError(host, err, detail)
	}
	if log != nil {
		_, _ = log.Write(output)
	}
	after, err := r.Discover(ctx, host)
	if err != nil {
		return "", nil, err
	}
	executable := after.Spot
	if method == User && after.UserSpot != "" {
		executable = after.UserSpot
	}
	if !path.IsAbs(executable) {
		return "", nil, errors.New("installer did not return an absolute executable path")
	}
	if strings.EqualFold(after.OS, "darwin") {
		return executable, json.RawMessage("{}"), nil
	}
	report, err := r.run(ctx, host, nil, log, executable, "server", "install", "--json")
	return executable, report, err
}

func installError(host string, err error, detail string) error {
	if err == nil {
		return nil
	}
	var remote *sshtunnel.RemoteError
	if errors.As(err, &remote) {
		if detail != "" {
			detail = ". " + detail
		}
		message := fmt.Sprintf("the Spot installer failed on %s with exit status %d. Its message is above%s", host, remote.ExitCode, detail)
		return &remoteCommandError{message: message, cause: err}
	}
	return fmt.Errorf("running the Spot installer on %s: %w", host, err)
}

func (r SSHRunner) CheckServer(ctx context.Context, host, executable string, autostart bool) (*RemoteServer, error) {
	if r.Verify != nil {
		return r.Verify(ctx, host, executable, autostart)
	}
	cmd, err := r.serverCommand(host, executable, autostart)
	if err != nil {
		return nil, err
	}
	output, err := r.output(ctx, cmd, nil, nil)
	if err != nil {
		return nil, err
	}
	var status RemoteServer
	if err := json.Unmarshal(output, &status); err != nil {
		return nil, err
	}
	if status.HostID == "" {
		return nil, errors.New("server status has no host ID")
	}
	return &status, nil
}

func (r SSHRunner) serverCommand(host, executable string, autostart bool) (sshtunnel.Command, error) {
	if !path.IsAbs(executable) {
		return sshtunnel.Command{}, errors.New("absolute Spot executable path required")
	}
	const verify = `set -eu
if [ "$(uname -s)" = Darwin ]; then
  exec "$1" server status --json "--autostart=$2"
fi
runtime=${XDG_RUNTIME_DIR:-/run/user/$(id -u)}
exec "$1" -S "unix://$runtime/spot/server.sock" server status --autostart=false --json`
	return r.command(host, "sh", "-c", verify, "spot-verify", executable, fmt.Sprint(autostart)), nil
}

func (r SSHRunner) Remove(ctx context.Context, host string, info HostInfo, log io.Writer) (json.RawMessage, error) {
	executable := info.UserSpot
	if executable == "" {
		executable = info.Spot
	}
	if !path.IsAbs(executable) {
		return nil, errors.New("Spot executable not found")
	}
	// ? The clean adapter uses the CLI rather than removing service files itself.
	output, err := r.run(ctx, host, nil, log, executable, "server", "uninstall", "--json")
	if err != nil {
		return nil, err
	}
	if !json.Valid(output) {
		return nil, errors.New("invalid uninstall response")
	}
	return output, nil
}
