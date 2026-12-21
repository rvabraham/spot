package apitypes

import (
	"errors"
	"fmt"
	"strings"
	"unicode"
	"unicode/utf8"
)

type Label string

func NormalizeLabel(label Label) (Label, error) {
	const maxRunes = 128
	trimmed := strings.TrimSpace(string(label))
	if !utf8.ValidString(trimmed) {
		return "", errors.New("label must be valid UTF-8")
	}
	count := 0
	for _, r := range trimmed {
		if unicode.IsControl(r) {
			return "", fmt.Errorf("label contains control character %U", r)
		}
		count++
		if count > maxRunes {
			return "", fmt.Errorf("label must be at most %d characters", maxRunes)
		}
	}
	return Label(trimmed), nil
}

func (l Label) String() string { return string(l) }
func (l Label) IsZero() bool   { return l == "" }
