package terminal

import (
	"encoding/base64"
	"encoding/binary"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"unicode/utf16"
)

func defaultLoginShell() string {
	for _, name := range []string{"pwsh.exe", "powershell.exe"} {
		if path, err := exec.LookPath(name); err == nil {
			return path
		}
	}
	return os.Getenv("ComSpec")
}

func fallbackLoginShell() string { return "cmd.exe" }

func (o ShellOptions) shellCommand(shell string) ([]string, error) {
	argv := []string{shell}
	if len(o.Command) == 0 {
		return append(argv, o.Args...), nil
	}
	base := strings.TrimSuffix(strings.ToLower(filepath.Base(shell)), ".exe")
	switch base {
	case "powershell", "pwsh":
		if !o.Interactive {
			argv = append(argv, "-NoProfile")
		}
		var script strings.Builder
		script.WriteString("&")
		for _, arg := range o.Command {
			script.WriteString(" '" + strings.ReplaceAll(arg, "'", "''") + "'")
		}
		script.WriteString("; $spotSucceeded = $?; if ($null -ne $LASTEXITCODE) { exit $LASTEXITCODE }; if (-not $spotSucceeded) { exit 1 }")
		encoded := []byte{}
		for _, ch := range utf16.Encode([]rune(script.String())) {
			encoded = binary.LittleEndian.AppendUint16(encoded, ch)
		}
		return append(argv, "-EncodedCommand", base64.StdEncoding.EncodeToString(encoded)), nil
	case "cmd":
		return append(append(argv, "/d", "/c"), o.Command...), nil
	default:
		if o.Login != nil && *o.Login {
			argv = append(argv, "-l")
		}
		if o.Interactive {
			argv = append(argv, "-i")
		}
		return append(append(argv, "-c", `exec "$@"`, shell), o.Command...), nil
	}
}

func ResolveExecutable(name string) (string, error) {
	path, err := exec.LookPath(name)
	if err != nil {
		return "", err
	}
	return filepath.Abs(path)
}
