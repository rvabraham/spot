package cli

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
)

func renderAPIJSON(out io.Writer, raw json.RawMessage, pretty bool) error {
	if len(bytes.TrimSpace(raw)) == 0 {
		return nil
	}
	var buf bytes.Buffer
	var err error
	if pretty {
		err = json.Indent(&buf, bytes.TrimSpace(raw), "", "  ")
	} else {
		err = json.Compact(&buf, raw)
	}
	if err != nil {
		return fmt.Errorf("formatting API result: %w", err)
	}
	buf.WriteByte('\n')
	_, err = buf.WriteTo(out)
	return err
}
