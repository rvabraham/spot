package cli

import (
	"context"
	"errors"
	"fmt"

	"github.com/spf13/cobra"
)

type exitStatuser interface {
	error
	ExitStatus() int
}

func ExitStatus(err error) int {
	if err == nil {
		return 0
	}
	if errors.Is(err, context.Canceled) {
		return 130
	}
	var status exitStatuser
	if errors.As(err, &status) {
		return status.ExitStatus()
	}
	return 1
}

type statusError struct {
	status int
	err    error
}

func (e *statusError) Error() string   { return e.err.Error() }
func (e *statusError) Unwrap() error   { return e.err }
func (e *statusError) ExitStatus() int { return e.status }

type quietExitError struct{ status int }

// arm64: 0x101158c00.
func (e *quietExitError) Error() string { return fmt.Sprintf("exit status %d", e.status) }

// arm64: 0x101158c70.
func (e *quietExitError) ExitStatus() int { return e.status }

type childExitError struct {
	status int
	err    error
}

func (e *childExitError) Error() string   { return e.err.Error() }
func (e *childExitError) Unwrap() error   { return e.err }
func (e *childExitError) ExitStatus() int { return e.status }

func withExitStatus(status int, err error) error {
	if err == nil {
		return nil
	}
	var existing exitStatuser
	if status == 1 && errors.As(err, &existing) {
		return err
	}
	return &statusError{status: status, err: err}
}

type serverError struct{ message string }

func (e *serverError) Error() string { return e.message }

type executionError struct {
	command *cobra.Command
	err     error
}

func (e *executionError) Error() string   { return e.err.Error() }
func (e *executionError) Unwrap() error   { return e.err }
func (e *executionError) ExitStatus() int { return ExitStatus(e.err) }

func commandUnavailable(cmd *cobra.Command) error {
	return fmt.Errorf("command %q is not implemented", cmd.CommandPath())
}

func commandUsageError(cmd *cobra.Command, err error) error {
	fmt.Fprintf(cmd.ErrOrStderr(), "Error: %v\n\nUsage:\n  %s\n\nRun %q for more information.\n", err, cmd.UseLine(), cmd.CommandPath()+" --help")
	return withExitStatus(2, err)
}

func reportMissingPlacement(cmd *cobra.Command, err error) error {
	var target *targetError
	if errors.As(err, &target) {
		cmd.PrintErrln(target)
	}
	return err
}
