package cli

import (
	"context"
	"errors"
	"fmt"
)

func (t *endpoint) withUserUnitHint(unit string, err error) error {
	if errors.Is(err, context.DeadlineExceeded) {
		return t.userUnitTimeoutError(unit, err)
	}
	return t.userUnitFailure(unit, err)
}

func (t *endpoint) userUnitFailure(unit string, err error) error {
	return fmt.Errorf("server unit %s did not answer; check systemctl --user status %s: %w", unit, unit, err)
}

func (t *endpoint) userUnitTimeoutError(unit string, err error) error {
	return fmt.Errorf("timed out waiting for %s; check journalctl --user -u %s: %w", unit, unit, err)
}
