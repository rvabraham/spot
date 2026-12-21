package terminal

import (
	"errors"
	"fmt"
	"strings"
)

type InputPart struct {
	Text  *string `json:"text"`
	Paste *string `json:"paste"`
	Key   *string `json:"key"`
}

func EncodeInput(parts []InputPart, bracketed bool, encodeKey func(KeyInput) (string, error)) (string, error) {
	if len(parts) == 0 {
		return "", errors.New("parts is empty, so there is nothing to send")
	}
	var text strings.Builder
	for i, part := range parts {
		present := 0
		for _, value := range []*string{part.Text, part.Paste, part.Key} {
			if value != nil {
				present++
			}
		}
		if present != 1 {
			problem := "none"
			if present > 1 {
				problem = "more than one"
			}
			return "", fmt.Errorf("parts[%d] has %s of text, paste, and key, but each part must have exactly one", i, problem)
		}
		switch {
		case part.Text != nil:
			text.WriteString(*part.Text)
		case part.Paste != nil:
			text.WriteString(PasteText(*part.Paste, bracketed))
		case part.Key != nil:
			key, err := ParseKeyInput(*part.Key)
			if err != nil {
				return "", fmt.Errorf("parts[%d]: key %q: %w", i, *part.Key, err)
			}
			for _, action := range []string{"press", "release"} {
				key.Action = action
				encoded, err := encodeKey(key)
				if err != nil {
					return "", fmt.Errorf("parts[%d]: key %q: %w", i, *part.Key, err)
				}
				text.WriteString(encoded)
			}
		}
	}
	return text.String(), nil
}
