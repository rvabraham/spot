package cli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"time"
)

type requestInvoker struct {
	endpoint *endpoint
	session  string
}

func (r requestInvoker) InvokeRaw(ctx context.Context, method string, payload json.RawMessage) (json.RawMessage, error) {
	return invokeRawTimeout(ctx, r.endpoint.timeout, r.endpoint.invokeAPI, r.session, method, payload)
}

// ? The fixture uses its generic request timeout and error classification.
func invokeRawTimeout(ctx context.Context, limit time.Duration, invoke func(context.Context, string, string, json.RawMessage) (json.RawMessage, error), session, method string, payload json.RawMessage) (json.RawMessage, error) {
	return requestWithTimeout(ctx, limit, method, func(ctx context.Context) (json.RawMessage, error) {
		return invoke(ctx, session, method, payload)
	})
}
func requestWithTimeout[T any](ctx context.Context, limit time.Duration, method string, run func(context.Context) (T, error)) (T, error) {
	request, cancel := context.WithTimeout(ctx, limit)
	defer cancel()
	result, err := run(request)
	if err != nil && errors.Is(request.Err(), context.DeadlineExceeded) {
		var zero T
		return zero, timeoutError(method, limit, err)
	}
	return result, classifyRequestError(err)
}

func classifyRequestError(err error) error {
	// ? Fixture control errors do not currently carry the native HTTP error type.
	var status interface{ StatusCode() int }
	if errors.As(err, &status) && status.StatusCode() == http.StatusNotFound {
		return withExitStatus(3, err)
	}
	return err
}

func timeoutError(method string, limit time.Duration, err error) error {
	return fmt.Errorf("%s timed out after %s; increase --timeout: %w", method, limit, err)
}
