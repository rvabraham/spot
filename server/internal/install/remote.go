package install

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"path"
	"strings"
)

type RemoteUnsupportedError struct {
	Host string
	OS   string
}

// arm64: 0x1011342f0.
func (e *RemoteUnsupportedError) Error() string {
	os := e.OS
	if os == "" {
		os = "an operating system that did not identify itself"
	}
	return fmt.Sprintf("This remote Spot operation is not supported on %s (%s). Nothing was changed", e.Host, os)
}

type HostInfo struct {
	OS        string `json:"os"`
	UID       int    `json:"uid"`
	User      string `json:"user,omitempty"`
	Sudo      string `json:"sudo,omitempty"`
	Spot      string `json:"spot,omitempty"`
	UserSpot  string `json:"user_spot,omitempty"`
	Systemctl string `json:"systemctl,omitempty"`
}

type Method string

const (
	User    Method = "user"
	Package Method = "package"
)

type RemoteOptions struct {
	Package    bool
	Channel    string
	Ask        func(string) (bool, error)
	Log        io.Writer
	ScriptURL  string
	HTTPClient *http.Client
	Autostart  bool
}

type RemoteServer struct {
	HostID string `json:"host_id"`
}

type RemoteResult struct {
	Host       string          `json:"host"`
	HostInfo   HostInfo        `json:"host_info"`
	Method     Method          `json:"method"`
	Executable string          `json:"executable"`
	Install    json.RawMessage `json:"install,omitempty"`
	Server     *RemoteServer   `json:"server,omitempty"`
	Warnings   []string        `json:"warnings,omitempty"`
}

type RemoteRemoveResult struct {
	Host       string
	HostInfo   HostInfo
	Executable string
	Uninstall  json.RawMessage
}

func (r RemoteResult) Result() (Result, error) {
	var result Result
	if len(r.Install) == 0 {
		return result, nil
	}
	err := json.Unmarshal(r.Install, &result)
	return result, err
}

func (r RemoteRemoveResult) Result() (RemoveResult, error) {
	var result RemoveResult
	err := json.Unmarshal(r.Uninstall, &result)
	return result, err
}

// ? The clean lifecycle accepts an explicit runner. Script CLI
// flags, staging and package-manager implementation remain runner concerns.
type RemoteRunner interface {
	Discover(context.Context, string) (HostInfo, error)
	Install(context.Context, string, HostInfo, Method, string, []byte, io.Writer) (string, json.RawMessage, error)
	Remove(context.Context, string, HostInfo, io.Writer) (json.RawMessage, error)
	CheckServer(context.Context, string, string, bool) (*RemoteServer, error)
}

var ErrDeclined = errors.New("remote change not confirmed")

// ? The fixture receives its remote runner rather than negotiating an SSH session here.
type remote struct {
	runner RemoteRunner
	host   string
}

func newRemote(runner RemoteRunner, host string) (*remote, error) {
	if runner == nil || host == "" {
		return nil, errors.New("remote runner and host are required")
	}
	return &remote{runner: runner, host: host}, nil
}

func confirm(options RemoteOptions, action, host string) error {
	if options.Ask == nil {
		return ErrDeclined
	}
	yes, err := options.Ask(fmt.Sprintf("%s Spot on %s?", action, host))
	if err != nil {
		return err
	}
	if !yes {
		return ErrDeclined
	}
	return nil
}

func discoverRemote(ctx context.Context, runner RemoteRunner, host string) (HostInfo, error) {
	info, err := runner.Discover(ctx, host)
	if err != nil {
		return info, err
	}
	switch strings.ToLower(info.OS) {
	case "linux", "darwin":
		return info, nil
	default:
		return info, &RemoteUnsupportedError{Host: host, OS: info.OS}
	}
}

func ApplyRemote(ctx context.Context, runner RemoteRunner, host string, options RemoteOptions) (RemoteResult, error) {
	result := RemoteResult{Host: host}
	remote, err := newRemote(runner, host)
	if err != nil {
		return result, err
	}
	info, err := discoverRemote(ctx, remote.runner, host)
	if err != nil {
		return result, err
	}
	result.HostInfo = info
	result.Method = User
	if options.Package {
		result.Method = Package
	}
	if err := remote.check(info, result.Method); err != nil {
		return result, err
	}
	action := "Install"
	if info.Spot != "" || info.UserSpot != "" {
		action = "Update"
	}
	if err := confirm(options, action, host); err != nil {
		return result, err
	}
	script, err := FetchScript(ctx, options.HTTPClient, options.ScriptURL)
	if err != nil {
		return result, err
	}
	result.Executable, result.Install, err = runner.Install(ctx, host, info, result.Method, options.Channel, script, options.Log)
	if err != nil {
		return result, err
	}
	if !path.IsAbs(result.Executable) {
		return result, errors.New("installer did not return an absolute executable path")
	}
	result.Server, err = runner.CheckServer(ctx, host, result.Executable, options.Autostart)
	if err != nil {
		return result, fmt.Errorf("verify Spot server on %s: %w", host, err)
	}
	if result.Server == nil {
		return result, fmt.Errorf("verify Spot server on %s: no server", host)
	}
	return result, nil
}

func (r *remote) check(info HostInfo, method Method) error {
	host := r.host
	switch {
	case method == Package && strings.EqualFold(info.OS, "darwin"):
		return fmt.Errorf("installing the Spot package on %s is not supported on macOS. Leave out --package to install Spot for your account alone", host)
	case method == Package && info.UID != 0 && info.Sudo == "":
		return fmt.Errorf("installing the Spot package on %s needs sudo, and %s does not have it. Log in as root, or leave out --package to install Spot for your account alone", host, host)
	case method == User && info.Spot == "/usr/bin/spot":
		return fmt.Errorf("%s already has the Spot package (%s). Pass --package to update it and set up your server with it, or remove the package first to install Spot in ~/.local/bin instead", host, info.Spot)
	default:
		return nil
	}
}

func RemoveRemote(ctx context.Context, runner RemoteRunner, host string, options RemoteOptions) (RemoteRemoveResult, error) {
	result := RemoteRemoveResult{Host: host}
	remote, err := newRemote(runner, host)
	if err != nil {
		return result, err
	}
	info, err := discoverRemote(ctx, remote.runner, host)
	if err != nil {
		return result, err
	}
	if !strings.EqualFold(info.OS, "linux") {
		return result, &RemoteUnsupportedError{Host: host, OS: info.OS}
	}
	result.HostInfo = info
	result.Executable = info.UserSpot
	if result.Executable == "" {
		result.Executable = info.Spot
	}
	if err := confirm(options, "Remove", host); err != nil {
		return result, err
	}
	result.Uninstall, err = runner.Remove(ctx, host, info, options.Log)
	return result, err
}
