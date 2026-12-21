package streamrelay

import "errors"

type unsupportedError struct{}

func (unsupportedError) Error() string { return "Unix sockets are not supported on Windows" }

func (unsupportedError) Unwrap() error { return errors.ErrUnsupported }
