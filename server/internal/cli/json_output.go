package cli

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
)

func renderRawJSON(out io.Writer, raw json.RawMessage) error {
	if len(bytes.TrimSpace(raw)) == 0 {
		raw = json.RawMessage("{}")
	}
	var buf bytes.Buffer
	if err := json.Indent(&buf, bytes.TrimSpace(raw), "", "  "); err != nil {
		return fmt.Errorf("formatting the server's JSON reply: %w", err)
	}
	buf.WriteByte('\n')
	_, err := buf.WriteTo(out)
	return err
}

func withLeadingMember(raw json.RawMessage, name string, value json.RawMessage) (json.RawMessage, error) {
	body := bytes.TrimSpace(raw)
	if len(body) == 0 {
		body = []byte("{}")
	}
	if body[0] != '{' || !json.Valid(body) {
		return nil, errors.New("reading the server's JSON reply: expected an object")
	}
	if !json.Valid(value) {
		return nil, errors.New("invalid JSON member value")
	}
	key, err := json.Marshal(name)
	if err != nil {
		return nil, err
	}
	fields := bytes.TrimSpace(body[1 : len(body)-1])
	result := append([]byte{'{'}, key...)
	result = append(result, ':')
	result = append(result, value...)
	if len(fields) != 0 {
		result = append(result, ',')
		result = append(result, fields...)
	}
	return append(result, '}'), nil
}
