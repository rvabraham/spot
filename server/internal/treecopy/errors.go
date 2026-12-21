package treecopy

import (
	"errors"
	"fmt"
	"os"
)

type Error struct {
	Path string
	Err  error
}

func (e *Error) Error() string {
	if e.Path == "" {
		return e.Err.Error()
	}
	return fmt.Sprintf("%s: %v", e.Path, e.Err)
}

func (e *Error) Unwrap() error { return e.Err }

func errf(path, format string, args ...any) error {
	return &Error{path, fmt.Errorf(format, args...)}
}

func osError(err error) error {
	var path *os.PathError
	if errors.As(err, &path) {
		return &Error{Err: err}
	}
	return err
}

type partialError struct {
	path string
	err  error
}

func (e *partialError) Error() string {
	return fmt.Sprintf("copied %s but could not sync its destination: %v", e.path, e.err)
}

func (e *partialError) Unwrap() error { return e.err }
