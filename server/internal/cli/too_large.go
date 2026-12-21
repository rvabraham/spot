package cli

import (
	"errors"
	"fmt"

	control "github.com/rvabraham/spot/server/internal/server/http"
)

type tooLargeError struct {
	message string
	err     error
}

func (e *tooLargeError) Error() string { return e.message }
func (e *tooLargeError) Unwrap() error { return e.err }

func requestTooLarge(err error, subject string) error {
	var formatted *tooLargeError
	if errors.As(err, &formatted) {
		return err
	}
	var oversized *control.RequestTooLargeError
	if !errors.As(err, &oversized) {
		return err
	}
	size, limit := (oversized.Size+1023)/1024, oversized.Limit/1024
	var message string
	if subject == "" {
		message = fmt.Sprintf("the request is too large to send: it is %d KiB, and the server accepts at most %d KiB", size, limit)
	} else {
		message = fmt.Sprintf("%s are too large to send: the request is %d KiB, and the server accepts at most %d KiB; pass less data", subject, size, limit)
	}
	if oversized.Limit <= 64<<10 {
		message += fmt.Sprintf("; use a server from Spot 0.1.0-preview.10 or later, which accepts %d KiB", 1024)
	}
	return withExitStatus(1, &tooLargeError{message: message, err: err})
}
