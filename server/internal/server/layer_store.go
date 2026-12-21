package server

import (
	"fmt"

	"github.com/rvabraham/spot/server/sdk/apitypes"
)

type StoreError struct {
	Code apitypes.ErrorCode
	Err  error
}

func (e *StoreError) Error() string                 { return e.Err.Error() }
func (e *StoreError) Unwrap() error                 { return e.Err }
func (e *StoreError) ErrorCode() apitypes.ErrorCode { return e.Code }

func storeErrorf(code apitypes.ErrorCode, format string, args ...any) error {
	return &StoreError{Code: code, Err: fmt.Errorf(format, args...)}
}
