package terminal

import (
	"fmt"
	"strconv"
	"strings"
)

type Theme struct {
	Foreground string   `json:"foreground"`
	Background string   `json:"background"`
	Cursor     string   `json:"cursor"`
	Palette    []string `json:"palette"`
	Scheme     string   `json:"scheme"`
}

func (in Theme) Sequence() ([]byte, error) {
	if in.Scheme != "" && in.Scheme != "light" && in.Scheme != "dark" {
		return nil, fmt.Errorf("bad_request: invalid color scheme")
	}
	color := func(value string) (string, error) {
		hex := strings.TrimPrefix(value, "#")
		if _, err := strconv.ParseUint(hex, 16, 24); err != nil || len(hex) != 6 {
			return "", fmt.Errorf("bad_request: expected a six-digit hex color")
		}
		return "rgb:" + hex[:2] + "/" + hex[2:4] + "/" + hex[4:], nil
	}
	var vt []byte
	for i, value := range []string{in.Foreground, in.Background, in.Cursor} {
		if value == "" {
			continue
		}
		rgb, err := color(value)
		if err != nil {
			return nil, err
		}
		vt = fmt.Appendf(vt, "\x1b]%d;%s\x1b\\", 10+i, rgb)
	}
	for _, entry := range in.Palette {
		index, value, ok := strings.Cut(entry, "=")
		n, err := strconv.ParseUint(index, 10, 8)
		if !ok || err != nil {
			return nil, fmt.Errorf("bad_request: expected a palette index from 0 to 255")
		}
		rgb, err := color(value)
		if err != nil {
			return nil, err
		}
		vt = fmt.Appendf(vt, "\x1b]4;%d;%s\x1b\\", n, rgb)
	}
	return vt, nil
}
