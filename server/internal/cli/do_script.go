package cli

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/spf13/cobra"
)

func isScriptArg(arg, targetOS string) bool {
	return arg == "-" || strings.HasSuffix(arg, ".lua") || strings.ContainsRune(arg, '/') ||
		(targetOS == "windows" && strings.ContainsRune(arg, '\\'))
}

func (t *endpoint) isScript(args []string, eval bool) bool {
	return eval || len(args) != 0 && isScriptArg(args[0], runtime.GOOS)
}

func (t *endpoint) doScript(cmd *cobra.Command, run actionRun, source string, args []string) error {
	name := "-e"
	if !cmd.Flags().Changed("eval") {
		if args[0] == "-" && cmd.Flags().Changed("args") && run.rawArgs == "-" {
			return errors.New("script and --args cannot both read stdin")
		}
		var err error
		name, source, err = readScript(args[0], cmd.InOrStdin())
		if err != nil {
			return err
		}
		args = args[1:]
	}
	raw, err := run.encodeArgs(cmd, nil, args)
	if err != nil {
		return err
	}
	return t.runLuaScript(cmd, run, name, source, raw)
}

func readScript(path string, stdin io.Reader) (name, source string, err error) {
	if path == "-" {
		data, err := io.ReadAll(stdin)
		if err != nil {
			return "", "", fmt.Errorf("reading script from stdin: %w", err)
		}
		return "stdin", string(data), nil
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return "", "", fmt.Errorf("reading script: %w", err)
	}
	name, err = filepath.Abs(path)
	if err != nil {
		return "", "", fmt.Errorf("reading script: %w", err)
	}
	return name, string(data), nil
}

func completeScriptFiles(prefix string) []string {
	entries, err := os.ReadDir(".")
	if err != nil {
		return nil
	}
	var matches []string
	for _, entry := range entries {
		name := entry.Name()
		if !entry.IsDir() && strings.HasSuffix(name, ".lua") && strings.HasPrefix(name, prefix) {
			matches = append(matches, name+"\tLua script")
		}
	}
	return matches
}
