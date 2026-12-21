package session

import (
	"errors"
	"fmt"

	"github.com/rvabraham/spot/server/sdk/apitypes"
)

// ? The sentinel messages are recovered; the global names are inferred.
var (
	ErrWindowNotFound = errors.New("window not found")
	ErrLayerNotFound  = errors.New("layer not found")
	ErrSplitNotFound  = errors.New("split not found")
	ErrMethodNotFound = errors.New("method not found")
)

type WindowNotFoundError struct {
	WindowID apitypes.WindowID
	Before   bool
}

func (e *WindowNotFoundError) Error() string {
	if e.Before {
		return fmt.Sprintf("before window %s not found", e.WindowID)
	}
	return fmt.Sprintf("window %s not found", e.WindowID)
}

func (e *WindowNotFoundError) Unwrap() error { return ErrWindowNotFound }

type LayerNotFoundError struct {
	LayerID apitypes.LayerID
}

func (e *LayerNotFoundError) Error() string {
	return fmt.Sprintf("layer %s not found", e.LayerID)
}

func (e *LayerNotFoundError) Unwrap() error { return ErrLayerNotFound }

type SplitNotFoundError struct {
	SplitID apitypes.SplitID
}

func (e *SplitNotFoundError) Error() string {
	return fmt.Sprintf("split %s not found", e.SplitID)
}

func (e *SplitNotFoundError) Unwrap() error { return ErrSplitNotFound }

type MethodNotFoundError struct {
	Method string
}

func (e *MethodNotFoundError) Error() string {
	return fmt.Sprintf("%s: %q", ErrMethodNotFound, e.Method)
}

func (e *MethodNotFoundError) Unwrap() error                 { return ErrMethodNotFound }
func (e *MethodNotFoundError) ErrorCode() apitypes.ErrorCode { return "method_not_found" }
