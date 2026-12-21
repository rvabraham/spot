package control

import (
	"errors"
	"net/http"
	"strings"

	"github.com/rvabraham/spot/server/sdk/apitypes"
)

type ResponseError struct {
	Code    string `json:"code"`
	Message string `json:"message"`
	Status  int    `json:"status"`
}

func (e *ResponseError) Error() string { return e.Message }

func ErrorForStatus(status int, err error) *ResponseError {
	code := "internal"
	switch status {
	case http.StatusBadRequest:
		code = "bad_request"
	case http.StatusNotFound:
		code = "not_found"
	case http.StatusConflict:
		code = "conflict"
	case http.StatusRequestEntityTooLarge:
		code = "too_large"
	case http.StatusGatewayTimeout:
		code = "timeout"
	}
	var typed interface{ ErrorCode() apitypes.ErrorCode }
	switch {
	case errors.As(err, &typed):
		code = string(typed.ErrorCode())
	default:
		legacy, _, _ := strings.Cut(err.Error(), ":")
		switch legacy {
		case "unknown method":
			code = "method_not_found"
		case "bad_request", "forbidden", "unauthorized", "not_found", "session_not_found",
			"method_not_found", "conflict", "too_large", "not_supported", "revision_too_low":
			code = legacy
		}
	}
	return &ResponseError{code, err.Error(), status}
}

// ? Match clean typed errors and the fixture's legacy code prefixes.
func StatusForError(err error) int {
	var coded interface{ ErrorCode() apitypes.ErrorCode }
	var code string
	switch {
	case err == nil:
		return http.StatusOK
	case errors.As(err, &coded):
		code = string(coded.ErrorCode())
	default:
		code, _, _ = strings.Cut(err.Error(), ":")
	}
	switch code {
	case "bad_request", "revision_too_low":
		return http.StatusBadRequest
	case "unauthorized":
		return http.StatusUnauthorized
	case "forbidden", "refused":
		return http.StatusForbidden
	case "not_found", "session_not_found", "unknown method", "method_not_found", "plugin_not_found":
		return http.StatusNotFound
	case "conflict":
		return http.StatusConflict
	case "too_large":
		return http.StatusRequestEntityTooLarge
	case "not_supported", "method not implemented":
		return http.StatusNotImplemented
	default:
		return http.StatusInternalServerError
	}
}
