package cli

import (
	"errors"
	"fmt"
	"io"

	"github.com/spf13/cobra"
)

func (t *endpoint) newCaptureCommandWithDescription() *cobra.Command {
	var sel blockSelection
	var format string
	var trim, unwrap bool
	cmd := &cobra.Command{Use: "capture", Args: cobra.NoArgs, RunE: func(cmd *cobra.Command, _ []string) error {
		switch format {
		case "text", "html", "vt":
		default:
			return fmt.Errorf("unknown capture format %q", format)
		}
		return t.captureTerminal(cmd, sel, format, trim, unwrap)
	}}
	sel.flags(cmd)
	cmd.Flags().StringVar(&format, "format", "text", "output text, html, or vt")
	cmd.Flags().BoolVar(&trim, "trim", false, "remove trailing blank lines")
	cmd.Flags().BoolVar(&unwrap, "unwrap", false, "join soft-wrapped lines")
	return cmd
}

func (t *endpoint) captureTerminal(cmd *cobra.Command, sel blockSelection, format string, trim, unwrap bool) error {
	// ? The fixture uses its shared control adapter for native block RPC calls.
	call, done, err := sel.terminalCall(t, cmd)
	if err != nil {
		return err
	}
	defer done()
	var first struct {
		Content string `json:"content"`
		ID      uint64 `json:"id"`
		EOF     bool   `json:"eof"`
	}
	if err := call("format", map[string]any{"format": format, "trim": trim, "unwrap": unwrap, "max_bytes": 48 << 10}, &first); err != nil {
		return err
	}
	readChunk := func(offset int) (string, bool, error) {
		var chunk struct {
			Data string `json:"data"`
			EOF  bool   `json:"eof"`
		}
		if err := call("blob_read", map[string]any{"id": first.ID, "offset": offset}, &chunk); err != nil {
			return "", false, err
		}
		if !chunk.EOF && chunk.Data == "" {
			return "", false, errors.New("empty capture chunk before EOF")
		}
		return chunk.Data, chunk.EOF, nil
	}
	out := cmd.OutOrStdout()
	text := first.Content
	offset := 0
	eof := first.EOF || first.ID == 0
	last := byte(0)
	for {
		if text != "" {
			if _, err := io.WriteString(out, text); err != nil {
				return err
			}
			last = text[len(text)-1]
			offset += len(text)
		}
		if eof {
			break
		}
		text, eof, err = readChunk(offset)
		if err != nil {
			return err
		}
	}
	if last != '\n' {
		_, err := io.WriteString(out, "\n")
		return err
	}
	return nil
}
