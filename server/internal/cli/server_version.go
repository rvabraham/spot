package cli

import (
	"fmt"
	"strings"
)

func tooOldError(err error, feature, method string) error {
	if err == nil {
		return nil
	}
	// ? The fixture serializes control errors as strings rather than typed RPC errors.
	code, _, _ := strings.Cut(err.Error(), ":")
	missing := code == "method_not_found"
	switch method {
	case "client.list", "client.keymap":
		missing = missing || code == "not_found"
	case "target.resolve client":
		missing = missing || code == "bad_request"
	case "session.move", "client.inspect", "client.perform", "client.set_label":
	default:
		return err
	}
	if missing {
		return withExitStatus(4, fmt.Errorf("this server is too old for %s; it needs Spot 0.1.0 or later", feature))
	}
	return err
}
