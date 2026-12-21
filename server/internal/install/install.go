package install

import "fmt"

type Manager string
type UnitSource string
type LogonRightState string
type SocketState string
type ServerOutcome string
type LingerState string

type RunValue struct {
	Key      string `json:"key"`
	Name     string `json:"name"`
	Command  string `json:"command"`
	Changed  bool   `json:"changed"`
	Disabled bool   `json:"disabled"`
}

type WindowsService struct {
	Name        string `json:"name"`
	DisplayName string `json:"display_name"`
	Account     string `json:"account"`
	Command     string `json:"command"`
	Created     bool   `json:"created"`
}

type Result struct {
	Manager         Manager         `json:"manager"`
	Units           UnitSource      `json:"units"`
	UnitDir         string          `json:"unit_dir"`
	Executable      string          `json:"executable"`
	RunValue        *RunValue       `json:"run_value"`
	Service         *WindowsService `json:"service"`
	RemovedRunValue *RunValue       `json:"removed_run_value"`
	LogonRight      LogonRightState `json:"logon_right"`
	EventSource     string          `json:"event_source"`
	Written         []string        `json:"written"`
	Removed         []string        `json:"removed"`
	Socket          SocketState     `json:"socket"`
	Server          ServerOutcome   `json:"server"`
	ServerPID       int             `json:"server_pid"`
	ServerReason    string          `json:"server_reason"`
	Linger          LingerState     `json:"linger"`
	LingerReason    string          `json:"linger_reason"`
}

type RemoveResult struct {
	Manager        Manager         `json:"manager"`
	Disabled       bool            `json:"disabled"`
	RunValue       *RunValue       `json:"run_value"`
	Service        *WindowsService `json:"service"`
	EventSource    string          `json:"event_source"`
	LogonRightKept bool            `json:"logon_right_kept"`
	Server         ServerOutcome   `json:"server"`
	ServerPID      int             `json:"server_pid"`
	Removed        []string        `json:"removed"`
	Kept           []string        `json:"kept"`
	LingerOn       bool            `json:"linger_on"`
}

type UnsupportedError struct{ OS string }

// ? Platform names are normalized; exact diagnostic copy is unverified.
func (e *UnsupportedError) Error() string {
	os := e.OS
	switch os {
	case "darwin":
		return `Error: Run "spot server start" for a server that runs until the machine restarts. spot server install, which starts one at boot, is not supported on macOS yet`
	case "freebsd":
		os = "FreeBSD"
	case "netbsd":
		os = "NetBSD"
	case "openbsd":
		os = "OpenBSD"
	}
	return fmt.Sprintf("server installation is not supported on %s", os)
}
