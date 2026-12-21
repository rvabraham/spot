package cli

import (
	"fmt"
	"strings"
)

func localServerError(err error) error {
	return fmt.Errorf("connecting to the local Spot server: %w", err)
}

func shellQuote(value string) string {
	return "'" + strings.ReplaceAll(value, "'", "'\\''") + "'"
}
