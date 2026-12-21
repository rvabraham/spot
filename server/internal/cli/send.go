package cli

import (
	"errors"
	"fmt"
	"io"
	"strings"
	"unicode/utf8"

	"github.com/spf13/cobra"
)

func (t *endpoint) newBlockSendCommand() *cobra.Command {
	var sel blockSelection
	var submit bool
	cmd := &cobra.Command{Use: "send [TEXT]", Args: cobra.MaximumNArgs(1), RunE: func(cmd *cobra.Command, args []string) error {
		var input io.Reader = cmd.InOrStdin()
		if len(args) == 1 {
			if args[0] == "" {
				return commandUsageError(cmd, errors.New("input must not be empty"))
			}
			input = strings.NewReader(args[0])
		}
		return reportMissingPlacement(cmd, t.blockSend(cmd, sel, input, submit))
	}}
	sel.flags(cmd)
	cmd.Flags().BoolVar(&submit, "submit", false, "press Enter after sending input")
	return cmd
}

func (t *endpoint) blockSend(cmd *cobra.Command, sel blockSelection, input io.Reader, submit bool) error {
	call, done, err := sel.terminalCall(t, cmd)
	if err != nil {
		return err
	}
	defer done()
	// ? The fixture sends UTF-8 chunks instead of buffering all of stdin.
	buf := make([]byte, 32<<10)
	var remainder []byte
	sent := false
	for {
		n, err := input.Read(buf)
		part := append(remainder, buf[:n]...)
		end := len(part)
		for start := max(0, end-utf8.UTFMax+1); start < end; start++ {
			if utf8.RuneStart(part[start]) && !utf8.FullRune(part[start:]) {
				end = start
				break
			}
		}
		if end > 0 {
			if !utf8.Valid(part[:end]) {
				return errors.New("terminal input is not UTF-8")
			}
			if err := call("write", map[string]string{"data": string(part[:end])}, nil); err != nil {
				return err
			}
			sent = true
		}
		remainder = append(remainder[:0], part[end:]...)
		if err == io.EOF {
			if len(remainder) > 0 {
				return errors.New("incomplete UTF-8 terminal input")
			}
			if !sent {
				return commandUsageError(cmd, errors.New("input must not be empty"))
			}
			if submit {
				return call("write", map[string]string{"data": "\r"}, nil)
			}
			return nil
		}
		if err != nil {
			return fmt.Errorf("reading stdin: %w", err)
		}
	}
}
